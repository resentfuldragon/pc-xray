#!/bin/sh
# Builds the Windows and Linux downloads into dist/. Needs Go and zip.
# After changing winres/: go run github.com/tc-hib/go-winres@latest make --in winres/winres.json --arch amd64
set -e
cd "$(dirname "$0")"
rm -rf dist
mkdir -p dist/pc-xray
export GOARCH=amd64 CGO_ENABLED=0
GOOS=windows go build -trimpath -ldflags "-s -w -H windowsgui" -o "dist/PC X-Ray.exe" .
GOOS=linux go build -trimpath -ldflags "-s -w" -o dist/pc-xray/pc-xray .
zip -q -j dist/PC-X-Ray-Windows.zip "dist/PC X-Ray.exe" LICENSE THIRD-PARTY-LICENSES.txt
cp linux/install.sh ui/icon.svg LICENSE THIRD-PARTY-LICENSES.txt dist/pc-xray/
chmod +x dist/pc-xray/install.sh
tar -C dist -czf dist/PC-X-Ray-Linux.tar.gz pc-xray
rm -rf dist/pc-xray
