# PC X-Ray

See what fills your disk, find files you have twice, and spot blurry photos. You look everything over before anything goes, and it goes to the Recycle Bin or Trash, never straight to nothing.

It works offline on Windows 10 and 11 and on Linux (64-bit Intel or AMD). Your files never leave your PC.

![The disk map: folders drawn as blocks, bigger blocks take more space](docs/disk-map.png)

## Install

Get the latest version from the Releases page of this repository.

**Windows:** unzip `PC-X-Ray-Windows.zip` and open `PC X-Ray.exe`. The app isn't signed, so Windows may warn about an unknown publisher. Click **More info**, then **Run anyway**.

**Linux:** unpack `PC-X-Ray-Linux.tar.gz` and run `./install.sh` in the `pc-xray` folder. It adds the app to your menu, for your user only. `./install.sh --remove` takes it away again.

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

You need [Go](https://go.dev/dl/) and `zip`. This makes both downloads in `dist/`:

```bash
./build.sh
```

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

To publish a version, make a new release on GitHub with a tag such as `v1.1`. GitHub tests it on Windows and Linux, builds both downloads and adds them to the release a few minutes later.

## License

[MIT](LICENSE). Included software is listed in [THIRD-PARTY-LICENSES.txt](THIRD-PARTY-LICENSES.txt).
