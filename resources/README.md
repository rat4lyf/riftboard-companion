# Windows application resources

These inputs identify the Riftboard Companion application to Windows. The company field is the project brand **Riftboard**; it does not assert a verified legal publisher or certificate identity. The executable remains unsigned until a release owner signs it with a legitimate publisher identity.

`../scripts/build-windows-resources.py` is a dependency-free Python 3 generator. It writes the Windows AMD64 COFF resource object `../riftboard_windows_amd64.syso`, which Go automatically includes in Windows AMD64 builds. Keep that object beside `main.go` when building.

The object embeds:

- Product/file version **1.4.27.0** and ordinary Windows version-information strings.
- An original geometric gold-diamond project icon at 32, 48 and 64 pixels, available through group-icon resource ID **1**.
- A manifest requesting **asInvoker**, `uiAccess=false`, system DPI awareness and Windows common controls v6. The application does not require administrator elevation.

From the source directory:

```bash
python3 scripts/build-windows-resources.py
python3 scripts/build-windows-resources.py --check
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags='-s -w -H=windowsgui' -o Riftboard.exe .
python3 scripts/build-windows-resources.py --check --verify-pe Riftboard.exe
```

The final command reads the linked PE's resource directory and checks its exact manifest, icon data and version strings against the inputs. Generation fixes COFF/resource timestamps at zero, producing identical output across repeated builds. The standard Go linker resolves resource data RVAs through AMD64 COFF relocations.

Adding application metadata or an icon is not code signing, malware analysis, or antivirus clearance. Native Windows testing and review of the final signed release remain separate release steps.
