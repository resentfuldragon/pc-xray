; Inno Setup script for the Windows installer, PCXRay-Setup-Windows-x64.exe.
; The workflow in .github/workflows/build.yml compiles it on Windows with
;   ISCC /DAppVersion=1.2.0 packaging\windows\pc-xray.iss
; after ./build.sh has made dist\PC X-Ray.exe and the WebView2 bootstrapper has been
; saved as dist\MicrosoftEdgeWebview2Setup.exe.

#ifndef AppVersion
  #error Pass the version: ISCC /DAppVersion=1.2.0 pc-xray.iss
#endif
#define AppName "PC X-Ray"
#define AppExe "PC X-Ray.exe"

[Setup]
; Never change AppId: Windows uses it to find the installed copy to update or remove.
AppId={{8AB0BA0D-02DE-4D54-877D-B14D8303D8ED}
AppName={#AppName}
AppVersion={#AppVersion}
AppVerName={#AppName} {#AppVersion}
AppPublisher=PC X-Ray
AppPublisherURL=https://libanadam.com
AppSupportURL=https://libanadam.com
VersionInfoVersion={#AppVersion}
VersionInfoProductName={#AppName}
VersionInfoDescription={#AppName} Setup
DefaultDirName={autopf}\{#AppName}
DefaultGroupName={#AppName}
DisableProgramGroupPage=yes
; Installs for the current user without asking for admin rights, or for everyone
; if the person picks that (or passes /ALLUSERS).
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog commandline
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0
OutputDir=..\..\dist
OutputBaseFilename=PCXRay-Setup-Windows-x64
SetupIconFile=..\..\winres\icon.ico
UninstallDisplayIcon={app}\{#AppExe}
UninstallDisplayName={#AppName}
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
CloseApplications=yes
; Code signing: once there is a certificate, define a sign tool in the workflow
; (ISCC "/Ssigntool=signtool.exe sign /fd sha256 /tr http://timestamp.digicert.com /td sha256 /f cert.pfx /p ... $f")
; and uncomment the next line so the installer and uninstaller are signed too.
;SignTool=signtool

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"

[Files]
Source: "..\..\dist\{#AppExe}"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\LICENSE"; DestDir: "{app}"; DestName: "LICENSE.txt"; Flags: ignoreversion
Source: "..\..\THIRD-PARTY-LICENSES.txt"; DestDir: "{app}"; Flags: ignoreversion
; Microsoft's small WebView2 setup, run only on the rare PC without the web view that
; draws the window. Without it the app still works, in the browser instead.
Source: "..\..\dist\MicrosoftEdgeWebview2Setup.exe"; DestDir: "{tmp}"; Flags: deleteafterinstall; Check: NeedsWebView2

[Icons]
Name: "{autoprograms}\{#AppName}"; Filename: "{app}\{#AppExe}"; Comment: "See what fills your disk, find duplicates and blurry photos"
Name: "{autodesktop}\{#AppName}"; Filename: "{app}\{#AppExe}"; Tasks: desktopicon

[Run]
Filename: "{tmp}\MicrosoftEdgeWebview2Setup.exe"; Parameters: "/silent /install"; StatusMsg: "Setting up Microsoft Edge WebView2..."; Flags: waituntilterminated; Check: NeedsWebView2
Filename: "{app}\{#AppExe}"; Description: "{cm:LaunchProgram,{#AppName}}"; Flags: nowait postinstall skipifsilent

[UninstallDelete]
; The window's cache and log, made by the app for the person who ran it.
Type: filesandordirs; Name: "{localappdata}\{#AppName}"

[Code]
const
  WebView2Key = 'Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}';

function HasWebView2(Root: Integer; Key: String): Boolean;
var
  V: String;
begin
  Result := RegQueryStringValue(Root, Key, 'pv', V) and (V <> '') and (V <> '0.0.0.0');
end;

function NeedsWebView2: Boolean;
begin
  Result := not (HasWebView2(HKLM32, 'SOFTWARE\' + WebView2Key) or
                 HasWebView2(HKLM64, 'SOFTWARE\' + WebView2Key) or
                 HasWebView2(HKCU, 'Software\' + WebView2Key));
end;
