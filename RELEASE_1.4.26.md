# Riftboard Companion 1.4.26

The companion now publishes confirmed ADC quest completion independently of boot ownership. If no boots were observed before completion, the unlocked extra slot stays visible when Riot later omits its marker. A reported first boot purchase fills it; reported upgrades and explicit clears retain their existing reconciliation behavior. The companion never invents a boot item or assumes completion without evidence.

The complete release also adds secured-dragon buff tooltips, same-element team totals and a claimed-soul effect tooltip, and retains all five 1.4.25 UI fixes. Those visual changes require the new Twitch assets. Update the Falix API as well, so the optional quest-completion field reaches the overlay.

Same-day scoped recovery from 1.4.23, 1.4.24 or 1.4.25 remains compatible for the same broadcaster/backend. A direct upgrade from 1.4.22 or older resets unscoped daily-session history once; settings remain compatible. Quest-purchase history keeps its compatible version-2 format. Recovery checks the local calendar date when the worker starts; this release does not add a running midnight reset.

From this folder:

```powershell
go test ./...
go vet ./...
$env:GOOS='windows'
$env:GOARCH='amd64'
$env:CGO_ENABLED='0'
go build -buildvcs=false -trimpath -ldflags='-s -w -H=windowsgui' -o Riftboard.exe .
```

Stop the existing worker before replacing the executable. This unsigned Windows 10/11 x64 cross-build still requires native Windows/League/Twitch acceptance checks; Defender/SmartScreen acceptance is not claimed. Permanently omitted Riot extra-slot contents remain unavailable.
