package data

import (
	"os"
	"os/exec"

	"github.com/ZhijieGears/gearkit/go/datapack/build"
)

const wasiSDK = "https://github.com/WebAssembly/wasi-sdk/releases/download/wasi-sdk-34/"

func Recipes() map[string]build.Recipe {
	return map[string]build.Recipe{
		"formulon": {File: &build.File{
			Name: "formulon.wasm", Version: "0.19.0", License: "Apache-2.0 AND MIT AND BSD-3-Clause AND Apache-2.0 WITH LLVM-exception",
			Attribution: "Formulon v0.19.0 (https://github.com/libraz/formulon, commit e49de9e5fcd9308af6d1f4849fc33f14a6c1db4e, Apache-2.0) with its dependencies miniz 3.1.2 (MIT), pugixml 1.16 (MIT), PCRE2 10.49 (BSD-3-Clause) and double-conversion 3.4.0 (BSD-3-Clause), the C and C++ libraries of wasi-sdk 34 (wasi-libc, libc++, Apache-2.0 WITH LLVM-exception and MIT), data/formulon/fixes.patch and data/formulon/glue.cpp, built for WebAssembly by data/formulon/build.sh",
			Inputs: append(wasiSDKs(),
				build.Input{Name: "formulon", URL: "https://github.com/libraz/formulon/archive/e49de9e5fcd9308af6d1f4849fc33f14a6c1db4e.tar.gz", SHA256: "668103df21d051f6e1ad929c6110646c2242bc5536f0f7c1ae81e7dd9f5c1269"},
				build.Input{Name: "double-conversion", URL: "https://github.com/google/double-conversion/archive/9dd6227ee3e29807183e56877f0282aeb40b8b1e.tar.gz", SHA256: "da0344a798588f83a1252acd1c5b2a27eab0f012b8d31ac6ad2d3b43119cb963"},
				build.Input{Name: "miniz", URL: "https://github.com/richgel999/miniz/releases/download/3.1.2/miniz-3.1.2.zip", SHA256: "f0446d863f9c19926ad9483c523fdc42e42b8d4a6a431d27e09d49c79a140d9a"},
				build.Input{Name: "pugixml", URL: "https://github.com/zeux/pugixml/releases/download/v1.16/pugixml-1.16.tar.gz", SHA256: "4cee1ca4aad395170f4c7a07824f3bdd41f28316c6e1e1090a1425b278ec0b4b"},
				build.Input{Name: "pcre2", URL: "https://github.com/PCRE2Project/pcre2/releases/download/pcre2-10.49/pcre2-10.49.tar.bz2", SHA256: "53c156e1ba416a20da8e65395daa132da0d80e76910424caca3fcdae7831d384"},
			),
			Build: func(inputs map[string]string, out string) error {
				cmd := exec.Command("bash", "data/formulon/build.sh", out, inputs["wasi-sdk"], inputs["formulon"], //nolint:gosec // the recipe's script and the inputs gearkit fetched by sha256
					inputs["double-conversion"], inputs["miniz"], inputs["pugixml"], inputs["pcre2"])
				cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
				return cmd.Run()
			},
			SHA256: "0e8d35855853de17ae267c62fac8a06064134d69a97ce26669a084783de4c4da",
		}},
	}
}

// wasiSDKs is wasi-sdk 34 for each host; sha256 as its GitHub release lists them for each asset (2026-12-09). The other
// inputs of Recipes: GitHub's archive of the commit a tag names where the project publishes no source archive
// (Formulon v0.19.0, double-conversion v3.4.0), else the release's own archive, with the sha256 of the downloaded
// file (2026-12-09); the versions are those Formulon v0.19.0's cmake/Fetch*.cmake pin.
func wasiSDKs() []build.Input {
	hosts := []struct{ platform, asset, sha string }{
		{"linux/amd64", "x86_64-linux", "b761e3a0721dbae9c09a0059e5fdb2bf917d1b4a8a7b430fb3b5aafb0984b2c4"},
		{"linux/arm64", "arm64-linux", "f7e243dff54d60bcc576e94d6166b69f410f2500ae4a9ceef34315be10e77971"},
		{"darwin/amd64", "x86_64-macos", "87d27fa8adc68dee59bfbf2e22a6d34ef717c34d6bf1d8af2a56fc929d9ce0eb"},
		{"darwin/arm64", "arm64-macos", "9c59398106b417f8f14913380fdf0097a8cc0ff4af9eb3ce0065a859e88d49e9"},
	}
	var in []build.Input
	for _, h := range hosts {
		in = append(in, build.Input{Name: "wasi-sdk", Platform: h.platform, URL: wasiSDK + "wasi-sdk-34.0-" + h.asset + ".tar.gz", SHA256: h.sha})
	}
	return in
}
