.PHONY: proto proto-docker tidy test lint up up-elk down logs clean

proto:
	mkdir -p gen
	protoc -I proto \
		--go_out=gen --go_opt=module=github.com/portfolio/go-commerce-microservices/gen \
		--go-grpc_out=gen --go-grpc_opt=module=github.com/portfolio/go-commerce-microservices/gen \
		proto/order/v1/order.proto proto/audit/v1/audit.proto proto/catalog/v1/catalog.proto

proto-docker:
	docker run --rm -v "$(CURDIR):/workspace" -w /workspace golang:1.23-alpine sh -c "\
		apk add --no-cache protobuf protobuf-dev && \
		go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.35.1 && \
		go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1 && \
		mkdir -p gen && \
		protoc -I proto --go_out=gen --go_opt=module=github.com/portfolio/go-commerce-microservices/gen \
			--go-grpc_out=gen --go-grpc_opt=module=github.com/portfolio/go-commerce-microservices/gen \
			proto/order/v1/order.proto proto/audit/v1/audit.proto proto/catalog/v1/catalog.proto"

tidy:
	go mod tidy

test:
	go test -v -race -coverprofile=coverage.out ./...

lint:
	golangci-lint run ./...

up:
	docker compose up --build -d

up-elk:
	LOG_LOGSTASH_ADDR=logstash:5000 docker compose --profile elk up --build -d

down:
	docker compose --profile elk down -v

logs:
	docker compose logs -f --tail=100

clean:
	rm -rf gen bin coverage.out
