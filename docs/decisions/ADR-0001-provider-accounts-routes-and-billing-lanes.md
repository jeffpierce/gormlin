# ADR-0001: Provider accounts, routes, and billing lanes

## Amendment — Jeff, 2026-12-18 17:58 PT

Jeff authorized a direct ChatGPT subscription Responses route alongside Codex until the direct route is proven through the GUI. The route type is `openai.subscription.responses` with canonical ID `RT-OPENAI-SUBSCRIPTION-RESPONSES`. It permits ordinary execution only. Its transport is HTTPS to the fixed origin `https://api.openai.com`; its credential class is a separate SIWC subscription session. It intends the subscription billing lane. Intended billing does not prove an observed charge classification.

The existing `openai.subscription.app-server` route, account, instance, binding, and IDs remain intact during this phase. The new route type creates no account, route instance, model binding, or credential record. Enrollment must create those coordinates from a verified sign-in, and dispatch must select the exact payer and route. There is no automatic subscription/API or direct/Codex fallback.

The direct integration must prove sign-in, model discovery, a streamed Responses turn with a local tool, host context and compaction, restart, account isolation, and a billing receipt before any Codex retirement. Historic receipts keep their original route identity. The controlling implementation plan is `C:/Users/jeffr/Documents/Gormlin/chatgpt-direct-plan-2026-12-18.md`.
