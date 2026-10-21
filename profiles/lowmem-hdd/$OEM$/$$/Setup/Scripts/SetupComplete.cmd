@echo off
rem Runs as SYSTEM after Setup and before anyone signs in. Nothing here may
rem stop Setup: every step is logged and no failure propagates.

setlocal enabledelayedexpansion
set LOG=%WINDIR%\Setup\Scripts\kintsugi.log
echo %DATE% %TIME% start >> "%LOG%"

rem Hibernation reserves a file the size of RAM and writes it on every
rem shutdown with Fast Startup on, which on a spinning disk is the slow part.
powercfg /h off >> "%LOG%" 2>&1
echo hibernation off: %ERRORLEVEL% >> "%LOG%"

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
rem first hours of use. Doing it here moves that cost to before the desktop.
set NGEN=%WINDIR%\Microsoft.NET\Framework\v4.0.30319\ngen.exe
if exist "%NGEN%" (
  "%NGEN%" executeQueuedItems /nologo /silent >> "%LOG%" 2>&1
  echo ngen: %ERRORLEVEL% >> "%LOG%"
)

echo %DATE% %TIME% done >> "%LOG%"
exit /b 0
