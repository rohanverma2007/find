FROM docker.io/library/golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY main.go index.html favicon.ico ./
COPY utils/ utils/
RUN apk add --no-cache upx && \
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v4 \
	go build -trimpath -tags nethttpomithttp2 \
	-ldflags="-s -w" -o /out/find . && \
	upx --best --lzma /out/find
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/find /find
EXPOSE 11081
ENTRYPOINT ["/find"]
