# Runtime media price comparisons

The compact Runtime price response adds `media_pricing.official_reference`.
This is a dated, display-only snapshot: payable rates still come from the
existing media billing configuration. Divide ACU's CNY output rate by the
official USD output rate multiplied by the comparison FX. Do not average
input and output rates, mix units, or use supplier costs or account credits.

Rates observed 2026-11-29. The [ECB reference fixing](https://www.ecb.europa.eu/stats/policy_and_exchange_rates/euro_reference_exchange_rates/html/index.en.html)
for 2026-11-27 quotes EUR/USD 1.0957 and EUR/CNY 7.2912; CNY per USD is
7.2912 / 1.0957. Fixed snapshot, not the settlement FX or a live FX feed.

| Source | Official output basis | USD |
| --- | --- | --- |
| [Google Gemini API](https://ai.google.dev/gemini-api/docs/pricing) | Standard, per million image output tokens, 3 Pro / 3.1 Flash / 3.1 Flash Lite / Nano Banana 2.1 | 120 / 60 / 30 / 30 |
| [xAI models](https://docs.x.ai/developers/models) | Grok Imagine Image / Image 2.0, per image | 0.02 / 0.04 |
| [xAI video](https://docs.x.ai/developers/models/grok-imagine-video) and [Video 1.5](https://docs.x.ai/developers/models/grok-imagine-video-1.5) | 480p output per second | 0.05 / 0.08 |
| [OpenAI official calculator](https://developers.openai.com/api/docs/guides/image-generation#calculating-costs) | Medium, 1024 × 1024, Image 2.5 / 2.6 (439 / 1449 output tokens) | 0.01317 / 0.04347 |
| Same OpenAI calculator | Medium, 3840 × 2160, Image 2 / 2.6 (3336 / 2855 output tokens) | 0.10008 / 0.08565 |

OpenAI output estimates use the official calculator's $30 per million output
tokens; inputs, edits, partial images, and optional fees are not included.
The calculator groups Sunburst and Flare by generation for these estimates;
the estimate is not a fixed direct-API per-image tariff or measured usage.
The ACU-only 4K and generic version labels use a disclosed model-family
benchmark, not a claim that the upstream mapped them to an exact official ID.
The `-c` Nano Banana variant likewise has a family reference. Unknown rows
or mismatched units have no comparison. The explicit dated GPT Image 2.5
snapshots and Google's published Nano Banana names map to the named release.
