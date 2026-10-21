@echo off
rem Collects what the first boot of a lowmem-hdd install did, into a text file
rem next to this script. Read-only: it changes nothing on the machine.
rem Copy it to a USB stick and run it there with "Run as administrator".

set OUT=%~dp0kintsugi-diag-%COMPUTERNAME%.txt
echo Collecting into %OUT% ...

> "%OUT%" (
  echo ===== %DATE% %TIME% on %COMPUTERNAME%
  net session >nul 2>&1 && echo elevated: yes || echo elevated: NO

  echo.
  echo ===== build
  rem UBR stays at the release revision until the restart that finishes a
  rem cumulative update installed at first boot.
  reg query "HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion" /v CurrentBuild
  reg query "HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion" /v UBR
  reg query "HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion" /v EditionID

  echo.
  echo ===== kintsugi.log
  type "%WINDIR%\Setup\Scripts\kintsugi.log" 2>&1

  echo.
  echo ===== kintsugi-updates.log
  type "%WINDIR%\Setup\Scripts\kintsugi-updates.log" 2>&1

  echo.
  echo ===== C:\Kintsugi, which first boot removes when it finishes
  dir /s /b "%SystemDrive%\Kintsugi" 2>&1

  echo.
  echo ===== installed applications
  dir /b "%ProgramFiles%" 2>&1
  rem An installer run from SetupComplete runs as SYSTEM; one that defaults to
  rem a per-user install ends up here instead, invisible to every account.
  echo --- in SYSTEM's own profile:
  dir /b "%WINDIR%\System32\config\systemprofile\AppData\Local" 2>&1

  echo.
  echo ===== services the profile disables, Start 4 = disabled
  for %%S in (WSearch SysMain DiagTrack dmwappushservice wuauserv MapsBroker) do (
    echo %%S
    reg query "HKLM\SYSTEM\CurrentControlSet\Services\%%S" /v Start 2>&1 | find "Start"
  )

  echo.
  echo ===== memory and disk, in KB and bytes
  wmic OS get FreePhysicalMemory,TotalVisibleMemorySize /value 2>&1 | find "="
  wmic logicaldisk where "DeviceID='%SystemDrive%'" get Size,FreeSpace /value 2>&1 | find "="
  powercfg /a 2>&1

  echo.
  echo ===== processes
  tasklist /fo table 2>&1
)

echo Done. Bring back: %OUT%
pause
