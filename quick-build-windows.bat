@echo off
setLocal
set CWD=%CD%
cd %~dp0
:: windows, linux, darwin
set GOOS=windows
:: amd64,  386
set GOARCH=amd64
set CGO_ENABLED=0
go build -ldflags="-s -w" -o go-build.exe
c:\green\tcc\upx -f --best --lzma go-build.exe
call cpfile go-build.exe c:\green\gbuild.exe
call cpfile go-build.exe c:\green\go\bin
cd %CWD%
endLocal

:: Windows
:: go build -ldflags="-H windowsgui" -o clipboard-downloader.exe