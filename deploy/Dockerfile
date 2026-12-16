# Stage 1: Build Web Frontend (Vite + React)
ARG NODE_IMAGE=node:22-alpine
ARG GO_IMAGE=golang:1.26-alpine
ARG ALPINE_IMAGE=alpine:3.20

FROM ${NODE_IMAGE} AS web-builder

WORKDIR /web
RUN npm config set registry https://registry.npmmirror.com
COPY web/package.json web/package-lock.json* ./
RUN npm install
COPY web/ ./
RUN npm run build

# Stage 2: Build Go Backend with Embedded Frontend (Single Binary)
FROM ${GO_IMAGE} AS app-builder

WORKDIR /app
ENV GOPROXY=https://goproxy.cn,direct
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# 将前端打包产物注入 webfs 目录，随 Go embed 烙印进二进制
COPY --from=web-builder /web/dist ./internal/webfs/dist
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /server ./cmd/server

# Stage 3: Minimal Alpine Runtime
FROM ${ALPINE_IMAGE}

RUN sed -i 's/dl-cdn.alpinelinux.org/mirrors.aliyun.com/g' /etc/apk/repositories && \
    apk --no-cache add ca-certificates tzdata
WORKDIR /app

COPY --from=app-builder /server .
COPY configs/ ./configs/
COPY ontology/ ./ontology/

EXPOSE 8080

ENTRYPOINT ["./server"]
