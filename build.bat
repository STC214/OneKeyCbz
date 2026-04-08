@echo off
setlocal enabledelayedexpansion

set "ROOT=%~dp0"
cd /d "%ROOT%"

if not exist ".gocache" mkdir ".gocache"
if not exist ".gotmp" mkdir ".gotmp"
if not exist "dist" mkdir "dist"

set "GOCACHE=%ROOT%.gocache"
set "GOTMPDIR=%ROOT%.gotmp"

where windres >nul 2>nul
if errorlevel 1 (
  echo windres not found.
  exit /b 1
)

del /q resource.syso version.syso dist\OneKeyCbz.exe dist\window.json dist\OneKeyCbz.exe.manifest 2>nul

python -c "from PIL import Image, ImageOps; src = Image.open('01.jpg').convert('RGBA'); size = 256; square = ImageOps.fit(src, (size, size), method=Image.Resampling.LANCZOS, centering=(0.5, 0.5)); square.save('01.ico', format='ICO', sizes=[(256, 256), (128, 128), (64, 64), (48, 48), (32, 32), (16, 16)])"
if errorlevel 1 exit /b 1

windres -i resource.rc -o resource.syso -O coff
if errorlevel 1 exit /b 1

go build -trimpath -ldflags "-H windowsgui" -o dist\OneKeyCbz.exe .
if errorlevel 1 exit /b 1

del /q resource.syso 01.ico 2>nul

echo Build complete: dist\OneKeyCbz.exe
endlocal
