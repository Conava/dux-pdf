# License texts

`scripts/third-party-licenses.sh` makes the list of licenses from the Go module cache, the submodules and the texts kept here, which neither of them has:

| Path | Source |
|---|---|
| `go.txt` | The `LICENSE` file of the Go distribution. |
| `go-font.txt` | `font/gofont/ttfs/README` of [golang.org/x/image](https://pkg.go.dev/golang.org/x/image), which `go mod vendor` leaves out. |
| `pdfium/` | The `licenses` directory of [pdfium-binaries](https://github.com/bblanchon/pdfium-binaries) `chromium/8193`, the PDFium revision inside go-pdfium 1.22.0's WebAssembly module. `pdfium-binaries.txt` is the `LICENSE` of the [`wasm-standalone` branch of jerbob92/pdfium-binaries](https://github.com/jerbob92/pdfium-binaries/tree/wasm-standalone), the fork that module is built from: its patches add code to PDFium. `brotli.txt` is from [google/brotli](https://github.com/google/brotli), whose dictionary is also in that module. dragonbox can be used under the Boost license or the Apache license, and only the Boost license is kept here. |
| `wasm-runtime/` | The C and C++ runtime linked into that module: [Emscripten](https://github.com/emscripten-core/emscripten), its musl, and LLVM's libc++, libc++abi and compiler-rt. |

Update `pdfium/` when go-pdfium is updated. go-pdfium's `README.md` names the PDFium revision (`Version:`).
