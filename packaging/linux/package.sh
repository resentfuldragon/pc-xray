#!/bin/sh
# Makes the Linux installers from the program that ./build.sh left in dist/linux/:
#   dist/pc-xray-linux-amd64.deb       for Debian, Ubuntu, Mint and others (apt)
#   dist/PCXRay-Linux-x86_64.AppImage  runs anywhere without installing or sudo
# Needs dpkg-deb. For the AppImage, set APPIMAGETOOL to appimagetool and RUNTIME to
# the AppImage runtime file (see .github/workflows/build.yml for where they come from).
set -eu
cd "$(dirname "$0")/../.."
version=$(sed -n 's/^const version = "\(.*\)"/\1/p' main.go)
bin=dist/linux/pc-xray
[ -x "$bin" ] || { echo "Run ./build.sh first" >&2; exit 1; }
[ -n "$version" ] || { echo "No version in main.go" >&2; exit 1; }

# The files both packages share, laid out under /usr.
stage() {
  root=$1
  install -D -m 755 "$bin" "$root/usr/bin/pc-xray"
  install -D -m 644 packaging/linux/pc-xray.desktop "$root/usr/share/applications/pc-xray.desktop"
  install -D -m 644 ui/icon.svg "$root/usr/share/icons/hicolor/scalable/apps/pc-xray.svg"
  for s in 16 32 48 64 256; do
    install -D -m 644 "winres/icon$s.png" "$root/usr/share/icons/hicolor/${s}x$s/apps/pc-xray.png"
  done
  install -D -m 644 LICENSE "$root/usr/share/doc/pc-xray/LICENSE"
  install -D -m 644 THIRD-PARTY-LICENSES.txt "$root/usr/share/doc/pc-xray/THIRD-PARTY-LICENSES.txt"
}

# .deb
deb=$(mktemp -d)
trap 'rm -rf "$deb" "${app:-}"' EXIT
stage "$deb"
{
  echo "Format: https://www.debian.org/doc/packaging-manuals/copyright-format/1.0/"
  echo "Upstream-Name: PC X-Ray"
  echo
  echo "Files: *"
  echo "License: MIT and others, see below"
  echo
  sed 's/^$/./; s/^/ /' LICENSE
  echo " ."
  sed 's/^$/./; s/^/ /' THIRD-PARTY-LICENSES.txt
} >"$deb/usr/share/doc/pc-xray/copyright"
mkdir -p "$deb/DEBIAN"
size=$(du -sk --exclude=DEBIAN "$deb" | cut -f1)
cat >"$deb/DEBIAN/control" <<CONTROL
Package: pc-xray
Version: $version
Architecture: amd64
Maintainer: PC X-Ray <https://libanadam.com>
Installed-Size: $size
Depends: libc6, libgtk-3-0t64 | libgtk-3-0, libwebkit2gtk-4.1-0 | libwebkit2gtk-4.0-37
Recommends: xdg-utils
Section: utils
Priority: optional
Homepage: https://libanadam.com
Description: See what fills your disk, find duplicates and blurry photos
 PC X-Ray draws your disk as a map of blocks, finds files you have twice and
 lists photos from blurriest to sharpest. You look everything over before
 anything goes, and it goes to the Trash. It works offline.
CONTROL
dpkg-deb --root-owner-group -Zxz --build "$deb" dist/pc-xray-linux-amd64.deb >/dev/null
echo "made dist/pc-xray-linux-amd64.deb ($version)"

# AppImage
if [ -z "${APPIMAGETOOL:-}" ]; then
  echo "APPIMAGETOOL not set, so no AppImage" >&2
  exit 0
fi
app=$(mktemp -d)
stage "$app"
cp packaging/linux/AppRun "$app/AppRun"
chmod 755 "$app/AppRun"
cp packaging/linux/pc-xray.desktop "$app/pc-xray.desktop"
cp ui/icon.svg "$app/pc-xray.svg"
cp winres/icon256.png "$app/.DirIcon"
chmod -R a+rX "$app"
ARCH=x86_64 VERSION="$version" APPIMAGE_EXTRACT_AND_RUN=1 \
  "$APPIMAGETOOL" --no-appstream ${RUNTIME:+--runtime-file "$RUNTIME"} "$app" dist/PCXRay-Linux-x86_64.AppImage
chmod 755 dist/PCXRay-Linux-x86_64.AppImage
echo "made dist/PCXRay-Linux-x86_64.AppImage"
