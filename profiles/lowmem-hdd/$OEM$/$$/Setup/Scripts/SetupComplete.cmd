@echo off
rem Runs as SYSTEM after Setup and before anyone signs in. Nothing here may
rem stop Setup: every step is logged and no failure propagates.

setlocal enabledelayedexpansion
set LOG=%WINDIR%\Setup\Scripts\kintsugi.log
echo %DATE% %TIME% start >> "%LOG%"

rem Updates the service tool staged because they cannot be applied offline.
rem First, so everything after runs against the updated system. On a slow
rem disk this is the long part of the first boot.
if exist "%SystemDrive%\Kintsugi\Updates\install.cmd" (
  call "%SystemDrive%\Kintsugi\Updates\install.cmd"
  echo updates: see kintsugi-updates.log >> "%LOG%"
)

rem Application installers, each run with the arguments in the .args file
rem beside it. The arguments matter: this runs as SYSTEM, so an installer
rem that defaults to a per-user install lands in SYSTEM's own profile, where
rem nobody ever sees it. Measured with Brave's StandaloneSilentSetup.
if exist "%SystemDrive%\Kintsugi\Apps" (
  for %%A in ("%SystemDrive%\Kintsugi\Apps\*.exe") do (
    set ARGS=
    if exist "%%~dpnA.args" set /p ARGS=<"%%~dpnA.args"
    start "" /wait "%%A" !ARGS!
    echo app %%~nxA !ARGS!: !ERRORLEVEL! >> "%LOG%"
  )
)

rem Everything staged under C:\Kintsugi has run; only the scripts remain.
rmdir /s /q "%SystemDrive%\Kintsugi"

rem Hibernation reserves a file the size of RAM and writes it on every
rem shutdown with Fast Startup on, which on a spinning disk is the slow part.
powercfg /h off >> "%LOG%" 2>&1
echo hibernation off: !ERRORLEVEL! >> "%LOG%"

rem Background jobs that run on a schedule and read the whole disk to do it.
for %%T in (
  "\Microsoft\Windows\Application Experience\Microsoft Compatibility Appraiser"
  "\Microsoft\Windows\Application Experience\ProgramDataUpdater"
  "\Microsoft\Windows\Customer Experience Improvement Program\Consolidator"
  "\Microsoft\Windows\Customer Experience Improvement Program\KernelCeipTask"
  "\Microsoft\Windows\Customer Experience Improvement Program\UsbCeip"
  "\Microsoft\Windows\DiskDiagnostic\Microsoft-Windows-DiskDiagnosticDataCollector"
  "\Microsoft\Windows\Windows Defender\Windows Defender Scheduled Scan"
) do (
  schtasks /Change /TN %%T /Disable >nul 2>&1
  echo task %%T: !ERRORLEVEL! >> "%LOG%"
)

rem The .NET native image queue otherwise drains in the background for the
rem first hours of use. Last, because the cumulative update above queues more.
set NGEN=%WINDIR%\Microsoft.NET\Framework\v4.0.30319\ngen.exe
if exist "%NGEN%" (
  "%NGEN%" executeQueuedItems /nologo /silent >> "%LOG%" 2>&1
  echo ngen: !ERRORLEVEL! >> "%LOG%"
)

echo %DATE% %TIME% done >> "%LOG%"
exit /b 0
