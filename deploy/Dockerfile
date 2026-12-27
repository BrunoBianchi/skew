# Servidor do ReleaseLab: guarda resultados, responde ao gate e fala com o GitHub.
# A imagem não tem shell, git nem navegador, então não executa testes. Para isso, rode o binário
# releaselab-api em uma máquina com as ferramentas do seu projeto (docs/SERVIDOR.md).
FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
COPY sdk sdk
ARG VERSION=
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/BrunoBianchi/skew/internal/version.value=$VERSION" -o /out/releaselab-api ./cmd/releaselab-api \
	&& mkdir /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/releaselab-api /usr/local/bin/releaselab-api
COPY --from=build --chown=nonroot:nonroot /out/data /data
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/releaselab-api"]
CMD ["serve", "--listen", ":8080", "--data", "/data"]
