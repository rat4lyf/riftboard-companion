# Riftboard Live Test (developer notes)

`Riftboard-LiveTest.exe` is the companion's Riot reader plus a tiny local web server
that serves the real Twitch overlay inside a simulated Twitch player. Testing only.

Build (Windows, from `companion-go/`):

1. Build the overlay exactly as for Twitch, then copy the upload's contents
   (overlay.html, assets/, fonts/, riftboard-config.js) into `livetest/overlay/`.
2. `go build -tags livetest -trimpath -ldflags="-s -w" -o Riftboard-LiveTest.exe .`
   (no `-H=windowsgui`: the console window shows the address and logs).

Without `-tags livetest` nothing here is compiled into the normal companion
(`livetest_off.go` sets `liveTestBuild = false`).

Local routes (127.0.0.1 only; requests for any other Host are refused):
- `/` test page; `/overlay.html` overlay with Twitch's helper swapped for `/__twitch-stub.js`
- `/api/scoreboard/:channel` same JSON the backend returns ({snapshot, updatedAt, session})
- `/api/objective-rules` serves `objective-rules.json` from next to the .exe, else 404
- `/__state` GET status / POST {source, region, streamerMode}

It never publishes anywhere, never writes the companion's saved session, and does
not start the companion's quest-control page, so it can run beside the real companion.
