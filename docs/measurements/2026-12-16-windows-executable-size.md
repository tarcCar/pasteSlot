# Windows executable size — 2026-12-16

The two Windows/amd64 executables were built from commit `bc193c1a7cde18e5e7f17be293fbc02b7432823c` with Go 1.26.5. The tracked source was clean at measurement time. The task plan was present as an ignored, untracked file and did not affect the build.

The reference machine ran Windows 11 Home, build 26300.9974, with an Intel Core i7-14650HX and 33,943,138,304 bytes of visible RAM. GOUI was pinned to v0.8.2.

| Build | File size |
| --- | ---: |
| Development, `-trimpath` | 11,810,816 bytes |
| Release-style, `-trimpath -ldflags="-s -w -H=windowsgui"` | 8,334,336 bytes |
| Reduction relative to development | 3,476,480 bytes (29.43%) |

Both builds used `GOOS=windows`, `GOARCH=amd64`, and `CGO_ENABLED=0`. From the repository root, the commands were as follows, with `$dev` and `$release` pointing to separate files in a newly created temporary directory.

```powershell
go build -trimpath -o $dev ./cmd/pasteslot
go build -trimpath '-ldflags=-s -w -H=windowsgui' -o $release ./cmd/pasteslot
(Get-Item -LiteralPath $dev).Length
(Get-Item -LiteralPath $release).Length
```

Both builds exited successfully and the lengths were positive. The temporary files and directory were removed afterward and the previous environment values restored. Neither executable was launched. No application helper processes were launched or included in the file lengths.

This comparison measures on-disk executable size only. It does not measure runtime memory, CPU, latency, or functional acceptance. The release-style build strips debugging information and uses the Windows GUI subsystem. It does not include the version provenance linker values shown in the README release example or installer files.
