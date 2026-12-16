# The app as one image: the web server, the websocket server and the scheduler are the same binary with different
# commands (see README, "Deployment"). Migrations, views and SQL are built into the binary; the image adds the Vite
# assets in public/ and a writable storage/.

FROM node:22-alpine AS assets
WORKDIR /src
COPY package.json package-lock.json ./
RUN npm ci --ignore-scripts
COPY vite.config.ts tsconfig.json tsconfig.base.json ./
COPY resources ./resources
COPY shared ./shared
COPY i18n ./i18n
COPY public ./public
RUN npm run build

FROM golang:1.27-alpine AS binary
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# timetzdata builds the time zone database in: plan schedules run on each household's own clock.
RUN CGO_ENABLED=0 go build -tags timetzdata -trimpath -ldflags="-s -w" -o /out/app .

FROM alpine:3.22
# The certificates for HTTPS to Gemini, Google and the mail provider, from the Go image, so this stage downloads nothing.
COPY --from=binary /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
RUN adduser -D -H -u 10001 app
WORKDIR /app
COPY --from=binary /out/app ./app
COPY --from=assets /src/public ./public
COPY --chown=app:app storage ./storage
USER app
ENV APP_ENV=production \
  APP_DEBUG=false \
  SERVER_HOST=0.0.0.0 \
  SERVER_PORT=8000
EXPOSE 8000 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s \
  CMD wget -q -O /dev/null http://127.0.0.1:8000/up || exit 1
CMD ["./app"]
