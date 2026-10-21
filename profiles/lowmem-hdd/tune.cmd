@echo off
rem Configures a serviced install.wim for a machine with 2 GB of RAM and a
rem spinning disk. Run between the media and iso phases of the service tool:
rem
rem   service.exe ... -phases install,boot,media -commit
rem   tune.cmd <media dir> <scratch dir> [apps dir]
rem   service.exe ... -phases iso -out <iso>
rem
rem An apps dir holds installers, each with an optional <name>.args file
rem holding the arguments that make it silent and machine-wide. Each must carry
rem a valid Authenticode signature; SetupComplete.cmd runs them at first boot.
rem
rem Configuration only: values are written into the image's own registry and
rem nothing is removed, so every one of them can be undone from the running
rem system (DESIGN.md, "Configuring an image is a different risk from
rem stripping one"). Requires an elevated prompt.

setlocal enabledelayedexpansion
if "%~2"=="" (
  echo usage: tune.cmd ^<media dir^> ^<scratch dir^>
  exit /b 2
)
set MEDIA=%~1
set MOUNT=%~2\mount-tune
set PROFILE=%~dp0
set APPS=%~3
set WIM=%MEDIA%\sources\install.wim

if not exist "%WIM%" (
  echo no install.wim at %WIM%
  exit /b 1
)

rem The service tool exports a single index, so the serviced image is index 1.
mkdir "%MOUNT%" 2>nul
dism.exe /English /Mount-Image /ImageFile:"%WIM%" /Index:1 /MountDir:"%MOUNT%" || exit /b 1

reg load HKLM\K_SYSTEM "%MOUNT%\Windows\System32\config\SYSTEM" >nul || goto :fail
reg load HKLM\K_SOFTWARE "%MOUNT%\Windows\System32\config\SOFTWARE" >nul || goto :fail
reg load HKU\K_DEFAULT "%MOUNT%\Users\Default\NTUSER.DAT" >nul || goto :fail

rem --- Services. Only services that exist on the image are touched: writing
rem Start under a missing key would create a service entry that never was.

rem Indexing is the largest source of background I/O on a spinning disk.
call :disable WSearch
rem Superfetch preloads into RAM there is none of. The prefetcher is a
rem different thing and stays on: on an HDD it is what makes boot and app
rem launch tolerable.
call :disable SysMain
rem Telemetry and its WAP push companion.
call :disable DiagTrack
call :disable dmwappushservice
rem The edition is frozen: there is nothing left to download, and a scan
rem against Windows Update costs the disk for hours to find that out.
call :disable wuauserv
call :disable MapsBroker

rem --- Machine policy.
call :set "HKLM\K_SOFTWARE\Policies\Microsoft\Windows\DataCollection" AllowTelemetry 0
call :set "HKLM\K_SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate\AU" NoAutoUpdate 1
call :set "HKLM\K_SOFTWARE\Policies\Microsoft\Windows\Windows Error Reporting" Disabled 1
rem Real-time scanning off; Defender stays installed and can scan on demand.
call :set "HKLM\K_SOFTWARE\Policies\Microsoft\Windows Defender\Real-Time Protection" DisableRealtimeMonitoring 1

rem --- Default profile, copied into every account created afterwards.
call :set "HKU\K_DEFAULT\Software\Microsoft\Windows\CurrentVersion\Explorer\VisualEffects" VisualFXSetting 2
rem OneDrive installs itself per user at first sign-in from this Run value.
reg query "HKU\K_DEFAULT\Software\Microsoft\Windows\CurrentVersion\Run" /v OneDriveSetup >nul 2>&1 && (
  reg delete "HKU\K_DEFAULT\Software\Microsoft\Windows\CurrentVersion\Run" /v OneDriveSetup /f >nul
  echo   default profile: OneDriveSetup removed from Run
)

call :unload
if errorlevel 1 goto :fail

rem --- First-boot script. Runs as SYSTEM before anyone signs in.
xcopy /e /i /y /q "%PROFILE%$OEM$" "%MEDIA%\sources\$OEM$" >nul || goto :fail
echo   $OEM$ copied onto the medium

if not "%APPS%"=="" (
  mkdir "%MEDIA%\sources\$OEM$\$1\Kintsugi\Apps" 2>nul
  for %%A in ("%APPS%\*.exe") do (
    powershell -NoProfile -Command "if ((Get-AuthenticodeSignature -LiteralPath '%%~fA').Status -ne 'Valid') { exit 1 }" || (
      echo   %%~nxA has no valid signature: not copied
      goto :fail
    )
    copy /y "%%~fA" "%MEDIA%\sources\$OEM$\$1\Kintsugi\Apps\" >nul || goto :fail
    if exist "%%~dpnA.args" copy /y "%%~dpnA.args" "%MEDIA%\sources\$OEM$\$1\Kintsugi\Apps\" >nul
    echo   app %%~nxA copied onto the medium
  )
)

dism.exe /English /Unmount-Image /MountDir:"%MOUNT%" /Commit || exit /b 1
echo tuned
exit /b 0

:disable
reg query "HKLM\K_SYSTEM\ControlSet001\Services\%~1" >nul 2>&1 || (
  echo   service %~1 not present on this image, left alone
  exit /b 0
)
reg add "HKLM\K_SYSTEM\ControlSet001\Services\%~1" /v Start /t REG_DWORD /d 4 /f >nul
echo   service %~1 disabled
exit /b 0

:set
reg add "%~1" /v %~2 /t REG_DWORD /d %~3 /f >nul
echo   %~2 = %~3
exit /b 0

:unload
rem A hive left loaded keeps the mount from unmounting.
set FAILED=0
for %%H in (HKLM\K_SYSTEM HKLM\K_SOFTWARE HKU\K_DEFAULT) do (
  reg query %%H >nul 2>&1 && (reg unload %%H >nul || set FAILED=1)
)
exit /b %FAILED%

:fail
echo FAILED: discarding the mount
call :unload
dism.exe /English /Unmount-Image /MountDir:"%MOUNT%" /Discard
exit /b 1
