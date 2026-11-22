FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod .
RUN go mod download
COPY *.go ./
COPY web/ web/
RUN go mod tidy && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /fileshare .

FROM alpine:3.21
RUN apk add --no-cache ca-certificates
COPY --from=build /fileshare /fileshare
EXPOSE 8080
CMD ["/fileshare"]
