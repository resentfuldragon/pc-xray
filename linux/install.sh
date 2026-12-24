#!/bin/sh
# Adds PC X-Ray to your app menu, for your user only. Run with --remove to undo.
set -e
cd "$(dirname "$0")"
data="${XDG_DATA_HOME:-$HOME/.local/share}"
bin="$HOME/.local/bin/pc-xray"
icon="$data/icons/hicolor/scalable/apps/pc-xray.svg"
menu="$data/applications/pc-xray.desktop"
if [ "$1" = "--remove" ]; then
  rm -f "$bin" "$icon" "$menu"
  echo "PC X-Ray has been removed."
  exit 0
fi
mkdir -p "$(dirname "$bin")" "$(dirname "$icon")" "$(dirname "$menu")"
install -m 755 pc-xray "$bin"
install -m 644 icon.svg "$icon"
cat > "$menu" <<DESKTOP
[Desktop Entry]
Type=Application
Name=PC X-Ray
Comment=See what fills your disk, find duplicates and blurry photos
Exec="$bin"
Icon=pc-xray
Categories=Utility;FileTools;
StartupWMClass=pc-xray
DESKTOP
echo "Done. PC X-Ray is in your app menu."
