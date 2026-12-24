@echo off
rem Serves the modules beside this file to download.gooey, on this PC only
rem (127.0.0.1, port 5000). Leave the window open while that page downloads.
"%~dp0gooey-registry.exe" -addr 127.0.0.1:5000 "%~dp0modules"
pause
