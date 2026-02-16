set -ex

# Does not handle changes to init script or db, these require manual action

COMMIT=$(git rev-parse HEAD)
REMOTE=alex@flounder.online
BUILD_DIR=/tmp/flounder-build
DEPLOY_DIR=/home/flounder/go-flounder

# Sync source and local dependencies to server
rsync -az --delete \
  --exclude '.git' \
  --exclude 'flounder' \
  --exclude 'flounder-arm64' \
  --exclude '*.db' \
  --exclude '*.db-shm' \
  --exclude '*.db-wal' \
  --exclude '*.rrd' \
  --exclude '.xcompile' \
  ./ "$REMOTE:$BUILD_DIR/flounder/"

rsync -az --delete --exclude '.git' \
  ../rrdmetrics/ "$REMOTE:$BUILD_DIR/rrdmetrics/"

# Build on server and deploy
ssh "$REMOTE" "cd $BUILD_DIR/flounder && CGO_ENABLED=1 go build -ldflags '-X main.BuildCommit=$COMMIT' -o flounder . && sudo cp flounder $DEPLOY_DIR/flounder && sudo rc-service flounder restart"
