package controller

type runtimeMediaReference struct {
	Unit       string  `json:"unit"`
	OutputUSD  float64 `json:"output_usd"`
	FX         float64 `json:"fx_cny_per_usd"`
	FXDate     string  `json:"fx_date"`
	ObservedAt string  `json:"observed_at"`
	SourceURL  string  `json:"source_url"`
	Model      string  `json:"model"`
	Basis      string  `json:"basis"`
	Estimated  bool    `json:"estimated,omitempty"`
	Family     bool    `json:"family_reference,omitempty"`
}

type mediaTariff struct {
	unit, model, source, basis string
	outputUSD                  float64
	estimated                  bool
}

const (
	googleMediaPrice = "https://ai.google.dev/gemini-api/docs/pricing#"
	xaiMediaPrice    = "https://docs.x.ai/developers/models/"
	openAIMediaCalc  = "https://developers.openai.com/api/docs/guides/image-generation#calculating-costs"
	mediaFXDate      = "2026-11-27"
	mediaFX          = 7.2912 / 1.0957 // ECB CNY/EUR divided by USD/EUR, same fixing.
)

var mediaTariffs = map[string]mediaTariff{
	"gemini-3-pro-image":          {"million_image_tokens", "Gemini 3 Pro Image", googleMediaPrice + "gemini-3-pro-image", "standard_image_tokens", 120, false},
	"gemini-3.1-flash-image":      {"million_image_tokens", "Gemini 3.1 Flash Image", googleMediaPrice + "gemini-3.1-flash-image", "standard_image_tokens", 60, false},
	"gemini-3.1-flash-lite-image": {"million_image_tokens", "Gemini 3.1 Flash Lite Image", googleMediaPrice + "gemini-3.1-flash-lite-image", "standard_image_tokens", 30, false},
	"gemini-nano-banana-2.1":      {"million_image_tokens", "Gemini Nano Banana 2.1", googleMediaPrice + "gemini-nano-banana-2.1", "standard_image_tokens", 30, false},
	"grok-imagine-image":          {"image", "Grok Imagine Image", xaiMediaPrice + "grok-imagine-image", "standard_image", 0.02, false},
	"grok-imagine-image-2.0":      {"image", "Grok Imagine Image 2.0", xaiMediaPrice + "grok-imagine-image-2.0", "standard_image", 0.04, false},
	"grok-imagine-video":          {"second", "Grok Imagine Video", xaiMediaPrice + "grok-imagine-video", "video_480p", 0.05, false},
	"grok-imagine-video-1.5":      {"second", "Grok Imagine Video 1.5", xaiMediaPrice + "grok-imagine-video-1.5", "video_480p", 0.08, false},
	// The official calculator publishes an output-token estimate, not a flat tariff.
	"gpt-image-2-4K":         {"image", "GPT Image 2", openAIMediaCalc, "image_medium_4k", 3336 * 30.0 / 1e6, true},
	"gpt-image-2.5":          {"image", "GPT Image 2.5 (Sunburst / Flare)", openAIMediaCalc, "image_medium_1k", 439 * 30.0 / 1e6, true},
	"gpt-image-2.6":          {"image", "GPT Image 2.6 (Sunburst / Flare)", openAIMediaCalc, "image_medium_1k", 1449 * 30.0 / 1e6, true},
	"gpt-image-2.6-4k":       {"image", "GPT Image 2.6 (Sunburst / Flare)", openAIMediaCalc, "image_medium_4k", 2855 * 30.0 / 1e6, true},
	"gpt-image-2.5-flare":    {"image", "GPT Image 2.5 Flare", openAIMediaCalc, "image_medium_1k", 439 * 30.0 / 1e6, true},
	"gpt-image-2.5-sunburst": {"image", "GPT Image 2.5 Sunburst", openAIMediaCalc, "image_medium_1k", 439 * 30.0 / 1e6, true},
	"gpt-image-2.6-flare":    {"image", "GPT Image 2.6 Flare", openAIMediaCalc, "image_medium_1k", 1449 * 30.0 / 1e6, true},
	"gpt-image-2.6-sunburst": {"image", "GPT Image 2.6 Sunburst", openAIMediaCalc, "image_medium_1k", 1449 * 30.0 / 1e6, true},
	// Seedance's official calculator bills by generated tokens. These per-second
	// values use the vendor's published 16:9, 720p, 5-second examples.
	"doubao-seedance-2.0":      {"second", "Doubao Seedance 2.0", "https://docs.volcengine.com/docs/ark/model-pricing?lang=zh&redirect=1", "official_720p_5s_example", 0.99 / mediaFX, false},
	"doubao-seedance-2.0-fast": {"second", "Doubao Seedance 2.0 Fast", "https://docs.volcengine.com/docs/ark/model-pricing?lang=zh&redirect=1", "official_720p_5s_example", 0.80 / mediaFX, false},
	"doubao-seedance-2.0-mini": {"second", "Doubao Seedance 2.0 Mini", "https://docs.volcengine.com/docs/ark/model-pricing?lang=zh&redirect=1", "official_720p_5s_example", 0.50 / mediaFX, false},
	"doubao-seedance-2.5":      {"second", "Doubao Seedance 2.5", "https://docs.volcengine.com/docs/ark/model-pricing?lang=zh&redirect=1", "official_720p_5s_example", 1.51 / mediaFX, false},
}

var mediaReferenceAliases = map[string]string{
	"nano-banana-2":                     "gemini-3.1-flash-image",
	"nano-banana-pro":                   "gemini-3-pro-image",
	"nano-banana-2.1":                   "gemini-nano-banana-2.1",
	"gemini-nano-banana-2.1-c":          "gemini-nano-banana-2.1",
	"gpt-image-2.5-flare-2026-09-08":    "gpt-image-2.5-flare",
	"gpt-image-2.5-sunburst-2026-09-08": "gpt-image-2.5-sunburst",
}

func officialRuntimeMediaReference(model, unit string) *runtimeMediaReference {
	listed := model
	if alias, ok := mediaReferenceAliases[model]; ok {
		listed = alias
	}
	tariff, ok := mediaTariffs[listed]
	if !ok || tariff.unit != unit {
		return nil
	}
	family := model == "gemini-nano-banana-2.1-c" || model == "gpt-image-2-4K" ||
		model == "gpt-image-2.5" || model == "gpt-image-2.6" || model == "gpt-image-2.6-4k"
	return &runtimeMediaReference{
		Unit: unit, OutputUSD: tariff.outputUSD, FX: mediaFX, FXDate: mediaFXDate,
		ObservedAt: "2026-11-29", SourceURL: tariff.source, Model: tariff.model,
		Basis: tariff.basis, Estimated: tariff.estimated, Family: family,
	}
}
