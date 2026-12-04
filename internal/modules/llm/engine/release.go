package engine

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/alexberardi/jarvis-server/internal/platform/engines"
)

// Flavour is a llama.cpp build variant: which GPU runtime the llama-server binary targets.
type Flavour string

const (
	FlavourCPU    Flavour = "cpu"
	FlavourCUDA   Flavour = "cuda"
	FlavourROCm   Flavour = "rocm"
	FlavourVulkan Flavour = "vulkan"
	FlavourMetal  Flavour = "metal"
)

// AllFlavours lists every flavour name, for validation and the admin UI.
var AllFlavours = []Flavour{FlavourCPU, FlavourCUDA, FlavourROCm, FlavourVulkan, FlavourMetal}

// ParseFlavour accepts a flavour name; "" and "auto" return "" (detect).
func ParseFlavour(s string) (Flavour, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || s == "auto" {
		return "", nil
	}
	for _, f := range AllFlavours {
		if string(f) == s {
			return f, nil
		}
	}
	return "", fmt.Errorf("unknown GPU backend %q (want auto, cpu, cuda, rocm, vulkan or metal)", s)
}

// GPUBackend is the engines package backend that sets the flavour's visibility variable.
func (f Flavour) GPUBackend() engines.GPUBackend {
	switch f {
	case FlavourCUDA:
		return engines.CUDA
	case FlavourROCm:
		return engines.ROCm
	case FlavourVulkan:
		return engines.Vulkan
	case FlavourMetal:
		return engines.Metal
	}
	return ""
}

// Kind is an engine program. jarvisd runs them through one code path: llama-server (LLM,
// vision, embeddings) and whisper-server (speech-to-text, D7), ggml programs with the same GPU
// backends, release layout and /health semantics; and the Python engines of pyengine.go
// (mlx-lm), OpenAI-compatible servers installed into a uv-managed environment.
type Kind string

const (
	KindLlama   Kind = "llama-server"
	KindWhisper Kind = "whisper-server"
)

// Kinds lists the engine kinds.
var Kinds = []Kind{KindLlama, KindWhisper, KindMLX}

// Release pins one kind's build (01 §3.6). Bumping it means replacing Assets with the new
// release's names, sizes and sha256 digests (GitHub's API lists them: `size`, `digest` per
// asset; our own engine releases also carry a SHA256SUMS file).
type Release struct {
	Kind  Kind
	Build string // upstream build tag (b12977); names the install directory
	// TagPrefix is prepended to Build to form the release tag the assets hang under: "" for
	// upstream llama.cpp releases (tag b12977), "engines-whisper-" for the whisper builds this
	// repo's CI publishes (tag engines-whisper-b5454).
	TagPrefix string
	// DefaultBaseURL is where assets are downloaded from: <base>/<Tag()>/<asset name>. The
	// settings llm.engine_base_url / stt.engine_base_url override it (a mirror, a test server),
	// with the same <tag>/<asset> layout below it.
	DefaultBaseURL string
	Assets         map[Platform]map[Flavour][]Asset
}

// Tag is the release tag the assets are published under.
func (r Release) Tag() string { return r.TagPrefix + r.Build }

// Asset is one release file. A flavour may need several (CUDA ships its runtime separately);
// all are extracted into the same directory.
type Asset struct {
	Name   string
	Size   int64
	SHA256 string
}

// Platform is a GOOS/GOARCH pair.
type Platform struct{ OS, Arch string }

// Host is the platform jarvisd runs on.
func Host() Platform { return Platform{runtime.GOOS, runtime.GOARCH} }

func (p Platform) String() string { return p.OS + "/" + p.Arch }

// Releases holds the pinned build of each kind.
//
// llama.cpp: CUDA is 12.x on x64 (it runs on any driver from the 12 series up) and 13.x where
// that is the only build (arm64). Upstream ships ROCm for x64 only; AMD elsewhere uses Vulkan.
//
// whisper.cpp: upstream ships only CPU builds for linux and windows plus CUDA for windows, so
// whisper-server builds come from this repo's own CI (.github/workflows/whisper-builds.yml),
// published as the release engines-whisper-<build> with a SHA256SUMS file: Metal on
// darwin/arm64 (static, shaders embedded), CPU, CUDA 12.8 (+ a cudart archive holding
// libcudart/libcublas/libcublasLt) and Vulkan on linux/amd64, CPU and Vulkan on linux/arm64.
// The windows archives in that release are upstream's, re-hosted byte for byte. No ROCm build:
// AMD GPUs use Vulkan. stt.engine_path still names an operator-installed binary instead.
var Releases = map[Kind]Release{
	KindLlama: {
		Kind: KindLlama, Build: "b12977",
		DefaultBaseURL: "https://github.com/ggml-org/llama.cpp/releases/download",
		Assets: map[Platform]map[Flavour][]Asset{
			{"linux", "amd64"}: {
				FlavourCPU:    {{"llama-b12977-bin-ubuntu-x64.tar.gz", 23770604, "59087e9af2e630a53bc41949c297b69a34d8c2b5aa6b60e1aa1fe11804d0a76b"}},
				FlavourVulkan: {{"llama-b12977-bin-ubuntu-vulkan-x64.tar.gz", 36505403, "0c594d3959fc30b3bec61f7a6a488552bc78d97f3793ebd9e96400a4c168381a"}},
				FlavourCUDA: {
					{"llama-b12977-bin-ubuntu-cuda-12.8-x64.tar.gz", 229754183, "894a5a682bf6dd95782b2f3225da8eb042ec99dc1d934b0d6d8ac1088a2b9ef9"},
					{"cudart-llama-b12977-bin-ubuntu-cuda-12.8-x64.tar.gz", 594373580, "55bdcd57443b431f9397a7256dc9d292ceb9b001e452405be0d72662bc948964"},
				},
				FlavourROCm: {{"llama-b12977-bin-ubuntu-rocm-10.0-x64.tar.gz", 305991898, "5ceb725790715a57e3dce0f4098bb46e8794fcc7cebb1d8af828d033d6a5f911"}},
			},
			{"linux", "arm64"}: {
				FlavourCPU:    {{"llama-b12977-bin-ubuntu-arm64.tar.gz", 19314037, "529eec8ca95e3efda5bfe0adc5d9b14ea034dfeb43d6916028f75e74aa071b8d"}},
				FlavourVulkan: {{"llama-b12977-bin-ubuntu-vulkan-arm64.tar.gz", 29302450, "de471cf4f19b56cf41e08ea224ab821977a5d04073e493719e1b37fea0148611"}},
				FlavourCUDA: {
					{"llama-b12977-bin-ubuntu-cuda-13.5-arm64.tar.gz", 228562021, "add44c88a3ba71f6738f7d8532786d1281a93606410e6e1cd53dd219828e0ca1"},
					{"cudart-llama-b12977-bin-ubuntu-cuda-13.5-arm64.tar.gz", 559873948, "30ce779518936d77631f76c507dfe944074b3b1e3018e900c4252377e1378853"},
				},
			},
			{"darwin", "arm64"}: {
				// Upstream macOS arm64 builds are Metal builds; "cpu" runs the same binary with -ngl 0.
				FlavourMetal: {{"llama-b12977-bin-macos-arm64.tar.gz", 17066377, "3eca6041c3a4e1a42c56136c34b88c55f5dc52028b8947f3e688548de1d7b1c9"}},
				FlavourCPU:   {{"llama-b12977-bin-macos-arm64.tar.gz", 17066377, "3eca6041c3a4e1a42c56136c34b88c55f5dc52028b8947f3e688548de1d7b1c9"}},
			},
			{"darwin", "amd64"}: {
				FlavourCPU: {{"llama-b12977-bin-macos-x64.tar.gz", 12780508, "3c8fd1a9910907f13bb47481499222bad2ad47d23772347cb1c16663ace83a0f"}},
			},
			{"windows", "amd64"}: {
				FlavourCPU:    {{"llama-b12977-bin-win-cpu-x64.zip", 25598865, "1c61e1b217253870cd32b1f8b066c8d9873776b30a3f26720f33468361dd78f8"}},
				FlavourVulkan: {{"llama-b12977-bin-win-vulkan-x64.zip", 38599391, "7eb25d19b6279242eadcd6bca45a1ffb2660b7de7fe074014ae6e2dc739c511f"}},
				FlavourCUDA: {
					{"llama-b12977-bin-win-cuda-12.4-x64.zip", 375547503, "0a95aeee1a1289fb88b982f40885d9a404a5d924d127c8f8b75e6242a24a9591"},
					{"cudart-llama-bin-win-cuda-12.4-x64.zip", 391443627, "8c79a9b226de4b3cacfd1f83d24f962d0773be79f1e7b75c6af4ded7e32ae1d6"},
				},
				FlavourROCm: {{"llama-b12977-bin-win-rocm-10.0-x64.zip", 314779399, "b9db5b399f73743623151d88bd246588b733423e8fedc1566228ba08a78d3d9e"}},
			},
			{"windows", "arm64"}: {
				FlavourCPU:    {{"llama-b12977-bin-win-cpu-arm64.zip", 13533655, "623c2062368a14660c16d837c6b9c71e36981f21ed0bb80e226ac631552f0782"}},
				FlavourVulkan: {{"llama-b12977-bin-win-vulkan-arm64.zip", 26096892, "11536dfbebeeecb78a628d7d25cc21cc620f685e90d1493b8cbf334078f79563"}},
			},
		},
	},
	KindWhisper: {
		Kind: KindWhisper, Build: "b5454", TagPrefix: "engines-whisper-",
		DefaultBaseURL: "https://github.com/alexberardi/jarvis-server/releases/download",
		Assets: map[Platform]map[Flavour][]Asset{
			{"linux", "amd64"}: {
				FlavourCPU:    {{"whisper-b5454-bin-ubuntu-x64.tar.gz", 7788163, "318ec9d6ec4b4fffa27fc8c7053b0c2a909cbde3f7e999c2c2b40784d6d41c90"}},
				FlavourVulkan: {{"whisper-b5454-bin-ubuntu-vulkan-x64.tar.gz", 21734696, "b3501e8dcb0d76c02ece96ee9be4a57931694bda97b7117a9838e51542ef3244"}},
				FlavourCUDA: {
					{"whisper-b5454-bin-ubuntu-cuda-12.8-x64.tar.gz", 161637727, "389a83cff995a22f1294fe64203bf723e34a3f2eafcaea8c5eade62155ab5b8a"},
					{"cudart-whisper-b5454-bin-ubuntu-cuda-12.8-x64.tar.gz", 594370562, "7571d0c703f7ccd56bde9d90aa65749bfcead6961dab9e843f15afa801f76bd9"},
				},
			},
			{"linux", "arm64"}: {
				FlavourCPU:    {{"whisper-b5454-bin-ubuntu-arm64.tar.gz", 4698052, "31d81c0daec8706ac507410cbbc7963a80d78f7969b6615454ed725257c5a494"}},
				FlavourVulkan: {{"whisper-b5454-bin-ubuntu-vulkan-arm64.tar.gz", 15879686, "a615a489d471128f47a44cb5ba76e98ac8806b37afcf5aaab9cb566dc01f9399"}},
			},
			{"darwin", "arm64"}: {
				// One Metal binary; "cpu" runs the same one with --no-gpu.
				FlavourMetal: {{"whisper-b5454-bin-macos-metal-arm64.tar.gz", 4318701, "abe0046724fe66408c82aa7fff753e3665235a943b44d4e85c403f10186a5308"}},
				FlavourCPU:   {{"whisper-b5454-bin-macos-metal-arm64.tar.gz", 4318701, "abe0046724fe66408c82aa7fff753e3665235a943b44d4e85c403f10186a5308"}},
			},
			// Windows: upstream's archives, re-hosted unchanged.
			{"windows", "amd64"}: {
				FlavourCPU:  {{"whisper-bin-x64.zip", 8928640, "6ba69e3482d7826214f90a6a9c84ca07782aec1e1d0c6a7c30c994fd5d816ccb"}},
				FlavourCUDA: {{"whisper-bin-win-cuda-12.4.0-x64.zip", 684913404, "afef0b881c500958921c3f5523b50e59ee2ec9b6f5cbd25b324c51ed308a957a"}},
			},
			{"windows", "arm64"}: {
				FlavourCPU: {{"whisper-bin-win-cpu-arm64.zip", 4371193, "28c37e7b598c3d9bbfef94f3bd67f2ee6f12b7c86f3da5edcf5e4308d615ff6d"}},
			},
		},
	},
}

// uvRelease is uv, which installs the Python engines (pyengine.go): astral-sh/uv's release,
// for the platforms some Python engine runs on (linux is there for vLLM, #300, windows for
// Transformers, #301).
var uvRelease = Release{
	Kind: KindUV, Build: "0.13.3",
	DefaultBaseURL: "https://github.com/astral-sh/uv/releases/download",
	Assets: map[Platform]map[Flavour][]Asset{
		{"darwin", "arm64"}:  {FlavourCPU: {{"uv-aarch64-apple-darwin.tar.gz", 14309841, "bf1e4fb6f5f5079a2902ad3f3a9e2d337575b226a1378f2449d8404353650608"}}},
		{"linux", "amd64"}:   {FlavourCPU: {{"uv-x86_64-unknown-linux-gnu.tar.gz", 16767662, "e4f169ec380f1793b898a6f1fcbacd22db25cf7ca0349a6e96ffb85b69998d04"}}},
		{"linux", "arm64"}:   {FlavourCPU: {{"uv-aarch64-unknown-linux-gnu.tar.gz", 15857962, "611ff684f193a84d2fdad29c5f12505d02ece94984c7c982cdde950eba5c95b9"}}},
		{"windows", "amd64"}: {FlavourCPU: {{"uv-x86_64-pc-windows-msvc.zip", 15204998, "bb701bd35b586c45966654ea2703c9bd116a6a4fc0a8ca755bd644c2c41c5ebe"}}},
	},
}

func init() { Releases[KindUV] = uvRelease }

// BinaryName is the kind's executable file name on a platform.
func (k Kind) BinaryName(p Platform) string {
	if p.OS == "windows" {
		return string(k) + ".exe"
	}
	return string(k)
}

// AssetsFor returns a kind's assets for a flavour on a platform, or an error naming the
// flavours that platform does have. A Python engine's asset is uv's release, and its error
// says what the engine needs.
func AssetsFor(k Kind, p Platform, f Flavour) ([]Asset, error) {
	if e, ok := PyEngines[k]; ok {
		if err := e.supports(p, f); err != nil {
			return nil, err
		}
		return AssetsFor(KindUV, p, FlavourCPU)
	}
	r, ok := Releases[k]
	if !ok {
		return nil, fmt.Errorf("unknown engine kind %q", k)
	}
	m, ok := r.Assets[p]
	if !ok {
		return nil, fmt.Errorf("no %s build for %s", k, p)
	}
	a, ok := m[f]
	if !ok {
		return nil, fmt.Errorf("no %s %s build for %s (available: %s)", f, k, p, strings.Join(FlavoursFor(k, p), ", "))
	}
	return a, nil
}

// FlavoursFor lists the flavours a kind has builds for on a platform, in AllFlavours order.
func FlavoursFor(k Kind, p Platform) []string {
	if e, ok := PyEngines[k]; ok {
		var out []string
		for _, f := range e.Platforms[p] {
			out = append(out, string(f))
		}
		return out
	}
	var out []string
	for _, f := range AllFlavours {
		if _, ok := Releases[k].Assets[p][f]; ok {
			out = append(out, string(f))
		}
	}
	return out
}

// AssetsSize is the total download size of a flavour's assets (0 if there is no build).
func AssetsSize(k Kind, p Platform, f Flavour) int64 {
	a, _ := AssetsFor(k, p, f)
	var n int64
	for _, x := range a {
		n += x.Size
	}
	return n
}
