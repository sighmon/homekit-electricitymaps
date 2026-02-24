package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/brutella/hap"
	"github.com/brutella/hap/accessory"
	"github.com/brutella/hap/characteristic"
	"github.com/brutella/hap/service"
)

type electricityMapsResponse struct {
	Status      string `json:"status"`
	CountryCode string `json:"countryCode"`
	Data        struct {
		Datetime             time.Time `json:"datetime"`
		CarbonIntensity      float64   `json:"carbonIntensity"`
		FossilFuelPercentage float64   `json:"fossilFuelPercentage"`
	} `json:"data"`
}

type exporterState struct {
	mu                   sync.RWMutex
	zone                 string
	countryCode          string
	carbonIntensity      float64
	fossilFuelPercentage float64
	dataTimestampSeconds float64
	lastSuccessTimestamp float64
	up                   float64
}

func (s *exporterState) setFailure() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.up = 0
}

func (s *exporterState) update(reading *electricityMapsResponse, zone string) {
	countryCode := reading.CountryCode
	if countryCode == "" {
		countryCode = zone
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.zone = zone
	s.countryCode = countryCode
	s.carbonIntensity = reading.Data.CarbonIntensity
	s.fossilFuelPercentage = reading.Data.FossilFuelPercentage
	s.dataTimestampSeconds = float64(reading.Data.Datetime.Unix())
	s.lastSuccessTimestamp = float64(time.Now().Unix())
	s.up = 1
}

func (s *exporterState) metricsText() string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	zone := s.zone
	if zone == "" {
		zone = "unknown"
	}
	country := s.countryCode
	if country == "" {
		country = "unknown"
	}

	label := fmt.Sprintf("zone=\"%s\",country_code=\"%s\"", escapeLabel(zone), escapeLabel(country))

	return fmt.Sprintf(`# HELP electricitymaps_carbon_intensity_gco2eq_per_kwh Latest carbon intensity from Electricity Maps in gCO2eq/kWh
# TYPE electricitymaps_carbon_intensity_gco2eq_per_kwh gauge
electricitymaps_carbon_intensity_gco2eq_per_kwh{%s} %.2f
# HELP electricitymaps_fossil_fuel_percentage Latest fossil fuel percentage from Electricity Maps
# TYPE electricitymaps_fossil_fuel_percentage gauge
electricitymaps_fossil_fuel_percentage{%s} %.2f
# HELP electricitymaps_data_timestamp_seconds Unix timestamp of the Electricity Maps datapoint
# TYPE electricitymaps_data_timestamp_seconds gauge
electricitymaps_data_timestamp_seconds{%s} %.0f
# HELP electricitymaps_up 1 when the latest API request succeeded, 0 otherwise
# TYPE electricitymaps_up gauge
electricitymaps_up{%s} %.0f
# HELP electricitymaps_last_success_timestamp_seconds Unix timestamp of the last successful API request
# TYPE electricitymaps_last_success_timestamp_seconds gauge
electricitymaps_last_success_timestamp_seconds{%s} %.0f
`, label, s.carbonIntensity, label, s.fossilFuelPercentage, label, s.dataTimestampSeconds, label, s.up, label, s.lastSuccessTimestamp)
}

func escapeLabel(s string) string {
	s = strings.ReplaceAll(s, `\\`, `\\\\`)
	s = strings.ReplaceAll(s, `"`, `\\"`)
	return strings.ReplaceAll(s, "\n", "")
}

var (
	apiURL          string
	apiToken        string
	zone            string
	pollInterval    time.Duration
	metricsPort     int
	homekitPin      string
	developmentMode bool
	clientTimeout   time.Duration
	rng             *rand.Rand
)

func init() {
	flag.StringVar(&apiURL, "api-url", "https://api.electricitymaps.com/v3/home-assistant", "Electricity Maps endpoint")
	flag.StringVar(&apiToken, "auth-token", "", "Electricity Maps auth token; can also be set via ELECTRICITYMAPS_TOKEN")
	flag.StringVar(&zone, "zone", "AU-SA", "Electricity Maps zone, e.g. AU-SA")
	flag.DurationVar(&pollInterval, "interval", 15*time.Minute, "time between API polls")
	flag.IntVar(&metricsPort, "port", 1006, "Prometheus exporter port")
	flag.StringVar(&homekitPin, "pin", "00102003", "Apple HomeKit accessory pin")
	flag.DurationVar(&clientTimeout, "http-timeout", 15*time.Second, "HTTP request timeout")
	flag.BoolVar(&developmentMode, "dev", false, "development mode with random sample data")
	flag.Parse()
	rng = rand.New(rand.NewSource(time.Now().UnixNano()))

	if apiToken == "" {
		apiToken = os.Getenv("ELECTRICITYMAPS_TOKEN")
	}

	if !developmentMode && apiToken == "" {
		log.Fatal("missing auth token: set --auth-token or ELECTRICITYMAPS_TOKEN")
	}
}

func main() {
	state := &exporterState{zone: zone, countryCode: zone}
	startMetricsServer(state)

	info := accessory.Info{
		Name:         "ElectricityMaps",
		SerialNumber: "electricitymaps",
		Manufacturer: "ElectricityMaps",
		Model:        "Carbon Intensity",
		Firmware:     "1.0.0",
	}

	acc := accessory.New(info, accessory.TypeSensor)
	airQuality := service.NewAirQualitySensor()
	acc.AddS(airQuality.S)

	humidity := service.NewHumiditySensor()
	acc.AddS(humidity.S)
	airQuality.S.AddS(humidity.S)

	server, err := hap.NewServer(hap.NewFsStore("./db"), acc)
	if err != nil {
		log.Fatal(err)
	}
	server.Pin = homekitPin

	httpClient := &http.Client{Timeout: clientTimeout}

	go func() {
		ticker := time.NewTicker(pollInterval)
		defer ticker.Stop()

		for {
			reading, err := fetchReading(httpClient)
			if err != nil {
				state.setFailure()
				log.Printf("fetch failed: %v", err)
			} else {
				airQuality.AirQuality.SetValue(airQualityFromCarbonIntensity(reading.Data.CarbonIntensity))
				renewablePercentage := 100 - reading.Data.FossilFuelPercentage
				humidity.CurrentRelativeHumidity.SetValue(renewablePercentage)
				humidity.CurrentRelativeHumidity.SetStepValue(0.1)

				state.update(reading, zone)
				countryCode := reading.CountryCode
				if countryCode == "" {
					countryCode = zone
				}

				log.Printf("zone=%s country=%s carbon_intensity=%.2f fossil_fuel_pct=%.2f data_at=%s",
					zone,
					countryCode,
					reading.Data.CarbonIntensity,
					reading.Data.FossilFuelPercentage,
					reading.Data.Datetime.Format(time.RFC3339),
				)
			}

			<-ticker.C
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		signal.Stop(signals)
		cancel()
	}()

	if err := server.ListenAndServe(ctx); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

func airQualityFromCarbonIntensity(carbonIntensity float64) int {
	switch {
	case carbonIntensity < 100:
		return characteristic.AirQualityExcellent
	case carbonIntensity < 200:
		return characteristic.AirQualityGood
	case carbonIntensity < 300:
		return characteristic.AirQualityFair
	case carbonIntensity <= 500:
		return characteristic.AirQualityInferior
	default:
		return characteristic.AirQualityPoor
	}
}

func fetchReading(client *http.Client) (*electricityMapsResponse, error) {
	if developmentMode {
		now := time.Now().UTC().Truncate(time.Hour)
		return &electricityMapsResponse{
			Status:      "ok",
			CountryCode: zone,
			Data: struct {
				Datetime             time.Time `json:"datetime"`
				CarbonIntensity      float64   `json:"carbonIntensity"`
				FossilFuelPercentage float64   `json:"fossilFuelPercentage"`
			}{
				Datetime:             now,
				CarbonIntensity:      100 + rng.Float64()*500,
				FossilFuelPercentage: rng.Float64() * 100,
			},
		}, nil
	}

	endpoint := fmt.Sprintf("%s?zone=%s", apiURL, zone)
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("auth-token", apiToken)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("unexpected HTTP status %s", resp.Status)
	}

	var reading electricityMapsResponse
	if err := json.NewDecoder(resp.Body).Decode(&reading); err != nil {
		return nil, err
	}
	if reading.Status != "ok" {
		return nil, fmt.Errorf("API status is %q", reading.Status)
	}

	return &reading, nil
}

func startMetricsServer(state *exporterState) {
	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(state.metricsText()))
	})

	addr := fmt.Sprintf(":%d", metricsPort)
	go func() {
		if err := http.ListenAndServe(addr, mux); err != nil {
			log.Fatalf("metrics server failed: %v", err)
		}
	}()

	log.Printf("Prometheus metrics available at http://localhost:%d/metrics", metricsPort)
}
