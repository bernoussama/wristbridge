FROM golang:1.27-alpine AS build
# go.mod can ask for a newer Go than a cached base image holds, so let Go fetch it.
ENV GOTOOLCHAIN=auto
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
# git describe names the build from the history the context brings. A tree whose .git is
# not a directory, such as a downloaded zip or a git worktree, builds as a dev build.
RUN apk add --no-cache git
COPY . .
RUN CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags="-s -w -X app/update.Running=$(git describe --tags --dirty 2>/dev/null || echo dev)" -o /app .

FROM alpine:3
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -u 10001 app \
    && install -d -o app -g app -m 700 /app/storage
COPY --from=build /app /app/app
WORKDIR /app
USER app
