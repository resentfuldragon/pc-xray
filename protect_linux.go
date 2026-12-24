//go:build linux

package main

const usersFolder = "home"

// Folders that belong to the system, matched at the top of the disk.
var systemAtRoot = map[string]uint8{
	"bin": lockSystem, "boot": lockSystem, "dev": lockSystem, "etc": lockSystem, "lib": lockSystem,
	"lib32": lockSystem, "lib64": lockSystem, "libx32": lockSystem, "proc": lockSystem, "root": lockSystem,
	"run": lockSystem, "sbin": lockSystem, "srv": lockSystem, "sys": lockSystem, "usr": lockSystem,
	"var": lockSystem, "tmp": lockSystem, "nix": lockSystem, "gnu": lockSystem, "efi": lockSystem,
	"sysroot": lockSystem, "ostree": lockSystem, "cdrom": lockSystem, "swapfile": lockSystem,
	"opt": lockApps, "snap": lockApps,
}
