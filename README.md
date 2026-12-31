# PC X-Ray

See what fills your disk, find files you have twice, and spot blurry photos. You look everything over before anything goes, and it goes to the Recycle Bin or Trash, never straight to nothing.

It works offline on Windows 10 and 11 and on Linux (64-bit Intel or AMD). Your files never leave your PC.

![The disk map: folders drawn as blocks, bigger blocks take more space](docs/disk-map.png)

## Install

Pick the download for your computer. These links always give the newest version.

| Your computer | Download |
| --- | --- |
| Windows 10 or 11 (64-bit) | [PCXRay-Setup-Windows-x64.exe](https://github.com/resentfuldragon/pc-xray/releases/latest/download/PCXRay-Setup-Windows-x64.exe) |
| Ubuntu, Linux Mint, Debian and others that use `apt` | [pc-xray-linux-amd64.deb](https://github.com/resentfuldragon/pc-xray/releases/latest/download/pc-xray-linux-amd64.deb) |
| Any other 64-bit Linux, or no admin rights | [PCXRay-Linux-x86_64.AppImage](https://github.com/resentfuldragon/pc-xray/releases/latest/download/PCXRay-Linux-x86_64.AppImage) |

Nothing else needs installing first.

### Windows

1. Download `PCXRay-Setup-Windows-x64.exe` and open it.
2. The installer isn't signed yet, so Windows SmartScreen may say "Windows protected your PC". Click **More info**, then **Run anyway**.
3. Choose whether to install for just you (no admin password needed) or for everyone, then click through. Tick **Create a desktop shortcut** if you want one.
4. Open **PC X-Ray** from the Start menu.

To remove it: **Settings → Apps → Installed apps → PC X-Ray → Uninstall**.

The window uses Microsoft Edge WebView2, which Windows 10 and 11 normally already have. On the rare PC without it, the installer fetches it from Microsoft. If that isn't possible, the app opens in your browser instead.

### Ubuntu, Linux Mint, Debian

1. Download `pc-xray-linux-amd64.deb`.
2. Double-click it and choose **Install** (Software Install, App Center or GDebi), or in a terminal:

   ```bash
   sudo apt install ./pc-xray-linux-amd64.deb
   ```

3. Open **PC X-Ray** from your app menu.

This also installs WebKitGTK, which draws the window, if your system doesn't have it. To remove it: `sudo apt remove pc-xray`.

### Any Linux, without installing (AppImage)

1. Download `PCXRay-Linux-x86_64.AppImage`.
2. Make it runnable: right-click → **Properties** → **Permissions** → tick **Allow executing file as program**. Or in a terminal: `chmod +x PCXRay-Linux-x86_64.AppImage`.
3. Double-click it. The first start also adds PC X-Ray to your app menu, for your user only.

No sudo needed. The window uses your system's WebKitGTK (`libwebkit2gtk-4.1`), which most desktops have; without it the app opens in your browser. If the AppImage won't start, install FUSE (`sudo apt install libfuse2` or `fuse3`), or run it with `--appimage-extract-and-run`. To take it out of the menu, run it once with `--remove`, then delete the file.

### Check a download (optional)

Each release also has `SHA256SUMS.txt`. Compare it with `sha256sum <file>` on Linux or `Get-FileHash <file>` in PowerShell.

### Older downloads

Each release still has `PC-X-Ray-Windows.zip` (just the program, no installer) and `PC-X-Ray-Linux.tar.gz` (run `./install.sh` in the `pc-xray` folder; `./install.sh --remove` undoes it) for anyone who prefers them.

PC X-Ray never goes online. Neither the app nor the installers download anything from this repository; the only download at install time is Microsoft's WebView2 on a Windows PC that lacks it.

## What it does

- **Disk map.** Every folder is a block, and bigger blocks take more space. Click to go in, or light up one kind of file, such as videos.
- **Duplicates.** Finds files with exactly the same contents, whatever they are called. One click marks the extra copies and keeps one of each.
- **Blurry photos.** Lists photos from blurriest to sharpest, including HEIC from iPhones. It can't tell a mistake from a blur you wanted, so look before you mark.
- **Review.** Everything you marked waits here until you say yes.

![Duplicates grouped together, with the extra copies marked](docs/duplicates.png)

## What it won't touch

- System files, installed programs, app data, and games managed by Steam and other launchers.
- Anything that changed after the scan. Each item is checked again right before it moves.
- Files on drives without a Recycle Bin, since that couldn't be undone.
- Folders with another disk or a network folder attached inside.

## Good to know

- If the window doesn't open within 25 seconds, the app opens in your browser instead. On Windows, `%LOCALAPPDATA%\PC X-Ray\log.txt` says why.
- On Linux the window needs WebKitGTK (`libwebkit2gtk-4.1`), which most desktops already have. Without it, the app uses your browser.

## Build it yourself

You need [Go](https://go.dev/dl/) and `zip`. This makes both programs and the simple downloads in `dist/`:

```bash
./build.sh
```

The installers are made from those: `packaging/linux/package.sh` makes the `.deb` (needs `dpkg-deb`) and, with [appimagetool](https://github.com/AppImage/appimagetool) given as `APPIMAGETOOL`, the AppImage. `packaging/windows/pc-xray.iss` is the [Inno Setup](https://jrsoftware.org/isinfo.php) script for the Windows installer. `.github/workflows/build.yml` shows every step.

This runs the tests. They move a few scratch files from your home folder to the Trash:

```bash
go test .
```

| Where | What |
| --- | --- |
| `ui/` | The interface |
| `walk*.go`, `store.go` | Reading folders and adding up sizes |
| `dups.go`, `blur.go`, `imaging.go` | Finding duplicates and scoring photos |
| `protect*.go` | Deciding what is off limits |
| `scan.go` | Marks, last checks and moving files |
| `platform_*.go`, `window*.go` | What differs between Windows and Linux |
| `packaging/` | The installers |

To publish a version:

1. Put the new version in `main.go` (`const version`) and in `winres/winres.json`, then run `go run github.com/tc-hib/go-winres@latest make --in winres/winres.json --arch amd64`.
2. Commit, then push a tag with the same version: `git tag v1.2.0 && git push origin v1.2.0`.

GitHub then tests it on Windows and Linux, builds the installers, tries installing, starting and removing each one, and adds them to the release for that tag, making the release if there isn't one. This takes about ten minutes. You can also run the **Build** workflow by hand from the Actions tab, with a tag to publish that release again.

## License

[MIT](LICENSE). Included software is listed in [THIRD-PARTY-LICENSES.txt](THIRD-PARTY-LICENSES.txt).
