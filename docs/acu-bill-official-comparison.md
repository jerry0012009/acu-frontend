# Official price comparison in ACU usage logs

The bill displays the exact settled CNY charge and a separate comparison:
settled charge divided by the official CNY cost of the same usage. This is
independent of the request protocol. Cache reads and writes are normalized
with the recorded accounting mode, and context tiers use total input.

If the frozen settlement reference is official, use its recorded amount.
Otherwise, only reprice using the official reference for the same model and
price-book version, and only when all used dimensions have rates. Do not use
today's tariff for an unmatched historical bill. Non-comparable bills retain
their actual charge and show the reference as unavailable. Settlement
coefficients are labeled separately in the administrative presentation.

Production review (2026-11-29 UTC): 41 of 81 model entries in the effective
book have a CNY platform settlement basis and a separate official benchmark.
This is model coverage, not a request-weighted count or a count of overcharges.
The Neon example has 47,121 input and 1,391 output tokens, no cache, and a
platform basis of CNY 0.162228. The recorded charge and provider cash cost
are both CNY 0.40557. The official benchmark is USD 0.162228 multiplied by
6.74 CNY/USD: CNY 1.09341672, yielding 0.37091988×. GPT-6.2 Sol's frozen
basis is already the official USD rate converted into CNY; its retail
coefficient 0.05 therefore also equals its official-price ratio.

Follow-up: freeze the separate official comparison amount, FX and provenance
at settlement for new bills, resolve historical references by exact book
version, then reuse those facts in the account savings summary. Keep these
changes separate from any retail repricing or refund decision.
