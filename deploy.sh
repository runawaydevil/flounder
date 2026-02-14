set -ex

# Does not handle changes to init script or db, these require manual action

# Cross-compile with CGO for Alpine Linux (musl)
COMMIT=$(git rev-parse HEAD)
CGO_ENABLED=1 GOOS=linux GOARCH=amd64 CC=x86_64-linux-musl-gcc go build -ldflags "-X main.BuildCommit=$COMMIT" -o flounder .

scp flounder alex@flounder.online:~
ssh alex@flounder.online "sudo mv flounder /usr/local/bin/flounder"
ssh alex@flounder.online "sudo rc-service flounder restart"
