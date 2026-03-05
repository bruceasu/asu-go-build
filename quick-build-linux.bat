@echo off
setLocal
set CWD=%CD%
cd %~dp0
:: windows, linux, darwin
set GOOS=linux
:: amd64,  386
set GOARCH=amd64
set CGO_ENABLED=0
go build -ldflags="-s -w" -o go-build
cd %CWD%
endLocal