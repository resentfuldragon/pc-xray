//go:build windows

package main

const usersFolder = "Users"

// Folders that belong to Windows, matched at the top of any drive.
var systemAtRoot = map[string]uint8{
	"$recycle.bin": lockSystem, "system volume information": lockSystem, "recovery": lockSystem,
	"boot": lockSystem, "efi": lockSystem, "$winreagent": lockSystem, "$windows.~bt": lockSystem,
	"$windows.~ws": lockSystem, "windows.old": lockSystem, "windows": lockSystem, "perflogs": lockSystem,
	"msocache": lockSystem, "config.msi": lockSystem, "documents and settings": lockSystem,
	"onedrivetemp": lockSystem, "$sysreset": lockSystem, "esd": lockSystem,
	"programdata": lockApps, "program files": lockApps, "program files (x86)": lockApps, "program files (arm)": lockApps,
}
