BINARY=hwfst

-include .env
export

.PHONY: build clean

build:
	go build -o ${BINARY} main.go

develop:
	air

check-influx:
	@make build
	./hwfst check --influx \
		--influx-token ${INFLUX_API_KEY} \
		--influx-org ${INFLUX_ORG} \
		--influx-bucket ${INFLUX_BUCKET}

clean:
	rm -f ${BINARY}