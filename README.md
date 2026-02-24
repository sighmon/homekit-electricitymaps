# HomeKit Electricity Maps

An Apple HomeKit accessory and Prometheus exporter that polls the Electricity Maps Home Assistant API every 15 minutes.

It publishes:
- HomeKit air quality (1-5): derived from `carbonIntensity` (gCO2eq/kWh)
- HomeKit humidity: `fossilFuelPercentage` (%)
- Prometheus metrics at `/metrics`

## Dependencies

- Go (1.22+ recommended)
- Electricity Maps API token
- Home app for pairing the accessory

## Installation

1. `cd ~/Coding/homekit/homekit-electricitymaps`
2. `go mod tidy`
3. Build with `go build homekit-electricitymaps.go`

## Run

```bash
go run homekit-electricitymaps.go \
  --auth-token="<token>" \
  --zone=AU-SA \
  --interval=15m \
  --port=1006
```

You can also set the token via env var:

```bash
export ELECTRICITYMAPS_TOKEN="<token>"
go run homekit-electricitymaps.go --zone=AU-SA
```

## Prometheus metrics

- `electricitymaps_carbon_intensity_gco2eq_per_kwh`
- `electricitymaps_fossil_fuel_percentage`
- `electricitymaps_data_timestamp_seconds`
- `electricitymaps_up`
- `electricitymaps_last_success_timestamp_seconds`

All metrics include `zone` and `country_code` labels.

## Flags

- `--api-url` (default `https://api.electricitymaps.com/v3/home-assistant`)
- `--auth-token` API token (or use `ELECTRICITYMAPS_TOKEN`)
- `--zone` zone to query, for example `AU-SA`
- `--interval` polling interval (default `15m`)
- `--port` exporter port (default `1006`)
- `--pin` HomeKit pairing pin (default `00102003`)
- `--http-timeout` request timeout (default `15s`)
- `--dev` use generated sample data instead of API requests

## Systemd service

Copy and adapt the service file for your install path:

```bash
sudo cp homekit-electricitymaps.service /lib/systemd/system/homekit-electricitymaps.service
sudo systemctl daemon-reload
sudo systemctl enable homekit-electricitymaps.service
sudo systemctl start homekit-electricitymaps.service
```
