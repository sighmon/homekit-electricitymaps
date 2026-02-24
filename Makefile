GOCMD=go
GOBUILD=$(GOCMD) build
GOGET=$(GOCMD) mod tidy
GORUN=$(GOCMD) run

export GO111MODULE=on

build:
	$(GOGET)
	$(GOBUILD) homekit-electricitymaps.go

run:
	$(GORUN) homekit-electricitymaps.go
