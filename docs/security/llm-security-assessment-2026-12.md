# Gormlin developer pilot: LLM security assessment

**Date:** 2026-12-07 · **Source pin:** [c363e34f65695678e14a7c52f4899657afbc2254](https://github.com/jeffpierce/gormlin/tree/c363e34f65695678e14a7c52f4899657afbc2254) · **Scope:** Apple Silicon macOS, 16–32 GB managed developer laptops. This public assessment intentionally omits organization-specific configuration and identifiers.

## Executive summary

**Decision:** The pilot is approved as a project. Readiness to expose corporate data and accounts is a separate gate. Use the pinned build only for isolated validation against synthetic projects and local fixtures, with untrusted web access off. Before managed distribution, verify the signed/notarized artifact and embedded browser patch and isolation (G06–G07). Before using real data or enterprise accounts, verify the identity, egress, filesystem, and approval controls below. No tenant settings or provider contract were reviewed.

Gormlin is a general-purpose developer agent, not a single-purpose bot. Plan/Project/Full, rule-based Ask/Deny, and local tool receipts provide a useful starting point (`internal/seam/permission_tier.go:8-15`; `internal/tools/registry.go:185-224`; `internal/tools/tool_unit.go:61-91`). **Plan is not a data-loss boundary. Project is not a workspace read boundary. Full runs commands with the operator’s authority.** (`internal/tools/tier_policy.go:83-149`; `internal/tools/fs/delete.go:87-95`; `internal/tools/exec/full_tier.go:16-23`.) Secure-tab OIDC is implemented when configured; enterprise delegation of tool grants is not demonstrated (`cmd/gormlin/sso_compose.go:16-35,51-56`; `internal/tools/permission.go:41-66`).

| Phase | Readiness conditions | Proposed owner |
| --- | --- | --- |
| Isolated validation | Disposable profile or device; synthetic data; no production credentials, enterprise mail/MCP, remote UI/tool faces, or open-web traffic on this pin. | Pilot lead + endpoint security |
| Managed pilot | Verify exact signed/notarized artifact, patched browser and effective sandbox. Enforce the approved configuration, routes and data classes. Withhold Full on corporate data and delegation or sensitive external actions until their controls pass. | Platform owner + endpoint security |
| Expansion | Verify per-user grants through child/DAG work, before-transfer data policy, safe workspace reads, aggregate run limits, memory isolation, retention, and incident/rollback controls. Record explicit residual-risk acceptance. | Security approver + service owners |

**Lead triage:** Matching Origin is not login; inbound tool faces are not client-authenticated. Assistant-specific approval for mail send is unverified. Search/fetch/navigate and agent handoff have partial policy, not mandatory disclosure approval. Ordinary chat does **not** auto-load remote Markdown images (`frontend/src/shell/TranscriptMarkdown.tsx:48-66`). Source review is not runtime attestation: no macOS binary, live tenant, confidential input, or adversarial reproduction was used.

## Method and source documents

- **Implemented** = working enforcement or evidence path in source, not necessarily enabled or deployed. **Skeleton** = usable primitives exist but not the named end-to-end control. **Planned** = design intent, not credited. **Gap** = missing control on a reviewed path or a missing assurance artifact, as labeled. **Unverified** does not mean absent.
- **Severity:** Critical holds the affected deployment path. High withholds the affected capability/data until an effective control or compensating restriction is tested. Medium is bounded exposure or operational assurance requiring an owner. These are pilot judgments, not CVSS or claims of exploitability.
- Directly read the [OWASP 2026 list](https://genai.owasp.org/top-10-for-llm-applications-2026/) and the ten [final item texts](https://github.com/GenAI-Security-Project/GenAI-LLM-Top10/tree/main/2026/final) through their repository source files. Directly consulted the PDFs [NIST AI 100-1](https://nvlpubs.nist.gov/nistpubs/ai/NIST.AI.100-1.pdf), ``5–6/Tables 1–4, and [NIST AI 600-1](https://nvlpubs.nist.gov/nistpubs/ai/NIST.AI.600-1.pdf), ``2–3. No material conclusion is based on a search snippet alone.
- Context only: the [NIST overlay project](https://csrc.nist.gov/projects/cosais) redirects to [COSIS](https://csrc.nist.gov/projects/cosis), renamed October 20, 2026. It names Assistant/LLM and single- and multi-agent use cases; no agent overlay draft was identified in its public [publications listing](https://csrc.nist.gov/Projects/cosis/publications). No overlay is mapped here. The NIST crosswalk is a selected readiness assessment, not certification.
- Source ranges throughout refer to the pin, not current branch line numbers. Negative conclusions are bounded by the search ledger at the end.

## OWASP Top 10 for LLM Applications (2026)

### LLM01 · [Prompt Injection](https://genai.owasp.org/llm2026/llm012026-prompt-injection/)

**Risk.** Browser, file, tool, or retained content can make an agent treat data as instructions. Tools and persistence increase the consequences.

**Implemented, selected inputs.** A fresh 16-byte cryptographic nonce marks each matching `SECURITY FRAME` delimiter pair; the scanner counts selected invisible Unicode and invalid UTF-8, preserving some legitimate formatting (`internal/untrustedcontent/frame.go:42-101,127-135`). Verified paths include search, selected browser results, WebMCP and remote MCP (`internal/tools/websearch/handler.go:99-124`; `internal/tools/browser/untrusted_frame.go:39-73,76-137`; `internal/tools/webmcp/frame.go:13-35`; `internal/mcpresult/map.go:50-117`). This is a provenance cue, not an instruction boundary or a filter for instructions in pixels. The registry checks role/tier and tool permissions before dispatch and installs a nested authorization hook (`internal/tools/registry.go:185-242`; `internal/tools/nested_authorization.go:9-44`).

**Gap G08 (High).** Framing is not universal: plain filesystem reads serialize the content directly (`internal/tools/fs/read.go:163-175`). Apply provenance consistently to files, delegated content and durable memory, separate trusted configuration, and test that untrusted data cannot change deterministic approval outcomes. G03–G05 bound effects; do not treat framing as sufficient.

### LLM02 · [Sensitive Information Disclosure](https://genai.owasp.org/llm2026/llm022026-sensitive-information-disclosure/)

**Risk.** Read-only workflows can still send data to models, search, browser destinations or other agents; retained context and diagnostics can also hold sensitive data.

**Implemented, partial.** macOS Keychain operations and diagnostic pattern redaction are present (`internal/secretstore/store_security_darwin.go:24-25,46-77`; `internal/diag/redact.go:13-56`). The inspected transcript path writes JSON records locally; it does not attest enterprise encryption, retention, or backups. Lower-tier command output is pattern-masked; Full returns it unmasked (`internal/conversation/transcript_files_append.go:78-99`; `internal/tools/exec/full_tier.go:48-65`).

**Gap G04 (High).** Ask/Deny rules can be configured, but the tool permission engine defaults to Allow when no rule applies (`internal/toolperm/match.go:79-109`). `web_search` sends query text to Brave; browser `fetch_page`/`navigate` transfer the requested URL subject to distinct tier and destination checks. `agents.message_main` sends text to another standing agent’s local Main inbox, with authority and size checks, not directly to a third party; any receiving model route is a separate boundary. None of these handlers supplies mandatory payload/recipient confirmation (`internal/tools/action_class.go:22-34,49-55,87-92`; `internal/tools/websearch/brave.go:51-68`; `internal/tools/webfetch/handler.go:62-103`; `cmd/gormlin/browsernavigation.go:72-94`; `internal/tools/conversations/message_main.go:59-81,98-115`; `internal/conversation/agent_main_message.go:57-78`). The fetch handler checks a changed final URL after navigation and may withhold the result, not undo contact. Full explicitly skips the URL guard (`internal/tools/webfetch/handler.go:85-103`; `internal/egress/guard.go:106-124`). Enforce destination and payload policy before transfer, including model routes and applicable redirects/subrequests; verify at the network boundary too.

**Gap G05 (High).** Plan and Project allow `fs.read` as a read action; the Project write/exec workspace checks do not constrain it. The resolver accepts absolute paths or cleans a joined path, then the reader uses ordinary OS path resolution without validating containment (`internal/tools/action_class.go:20-24`; `internal/tools/tier_policy.go:83-115,123-149`; `internal/tools/fs/delete.go:87-95`; `internal/tools/fs/read.go:73-95`). That follows accessible symlinks; Windows junction/UNC behavior is inferred from source semantics, not tested, and UNC is not a macOS finding. Explicit operator path rules are available (`internal/tools/permission.go:64-66,127-173`). Use descriptor-relative, containment-safe access to authorized roots, with sensitive paths excluded and no implicit external-link traversal.

### LLM03 · [Excessive Agency](https://genai.owasp.org/llm2026/llm032026-excessive-agency/)

**Risk.** Broad privileges, general tools and autonomous execution can amplify mistakes. Retain the general-purpose assistant. OWASP mitigations **1–3** (minimize tools, minimize functionality, avoid open-ended tools) are a deliberate design tradeoff, not counted as satisfied. Apply **4–9**:

| Mitigation | Status and residual requirement |
| --- | --- |
| **4. Minimize downstream permissions** | **Implemented, partial.** Host tiers restrict actions; Project bounds writes and the exec working directory, and disallows computer use. Full is broadly admitted at the tier gate and can run commands without process sandboxing. macOS lower-tier exec confinement is not a blanket read or network sandbox. The M365 preset requests a broad read/write surface and hides account-management tools (`internal/tools/tier_policy.go:83-149`; `internal/tools/exec/full_tier.go:16-23`; `internal/sandbox/sbpl_darwin.go:14-32`; `internal/tools/exec/container_mode.go:24-45`; `internal/ms365mcp/config.go:13-36,48-67`). G03–G05. |
| **5. Execute in the user’s context** | **Implemented** for configured secure-tab reach: OIDC signature and issuer/audience/expiry validation and role-based origin decisions; no configured SSO means unrestricted secure-tab reach (`internal/sso/idtoken.go:62-108,125-173,178-194`; `internal/sso/reach.go:65-98`; `docs/manual/admin-secure-browsing.md:28-47`). **Skeleton** for enterprise tool identity: reusable OIDC primitives, not an Entra-backed per-tool authorization boundary. **Planned** gateway: bind original user, tenant, granted scope, audience and expiry to direct calls, queued work, children and DAG workers and re-check at execution/revocation. Today the host permission request uses the standing agent and conversation/operation; lower tiers refuse spawn rather than prove parent-tier inheritance, and Project refuses the reviewed DAG submission path (`internal/tools/permission.go:41-66`; `internal/tools/tier_policy.go:15-18,83-115`; `internal/tools/child/family.go:161-183,201-235`). G03. |
| **6. Require user approval** | **Implemented, configurable** Ask/Always/Deny and conversation grants. An Ask without an operator conversation is refused (`internal/toolperm/match.go:78-109`; `internal/tools/permission.go:69-104`). **Unverified**: a pinned Assistant-specific mail-send Ask rule. The M365 preset exposes mail through MCP and does not establish one (`internal/ms365mcp/config.go:13-36,48-67`; `docs/manual/teams-mcp.md:3-14`). Verify deployed policy and downstream identity before enabling mail; bind fresh confirmation to the exact recipient and effect for high-impact sends. G03. |
| **7. Complete mediation** | **Implemented, partial** in the registry and native host-tool ingress (`internal/tools/registry.go:193-242`; `internal/message/host_tool_execute.go:78-109`). Separate viewer/MCP and egress controls below prevent a claim of full coverage. Add graduated allow/audit, warn, block and escalate decisions independently of the model. G01–G04. |
| **8. Monitor tool use** | **Implemented, local receipts** for outcome/effect/cause and refusal rule/revision, plus frame scan counts (`internal/tools/tool_unit.go:61-91,106-141`; `internal/tools/permission.go:116-124`; `internal/untrustedcontent/frame.go:104-124`). **Gap G13 (Medium):** pilot log ingest, coverage, retention, response and alerts not verified. |
| **9. Rate limit** | **Implemented, partial** for search/fetch and provider request usage. Not a demonstrated aggregate descendant/tool circuit breaker (`internal/tools/websearch/limiter.go:17-37,65-77`; `internal/tools/webfetch/gate.go:12-44`; `internal/usage/policy.go:153-179`; `internal/usage/money_policy_admission.go:49-88`; `internal/message/toolloop.go:52-64`). G10. |

**G01 (High if enabled):** The opt-in LAN listener is HTTP; WebSocket admission checks matching Origin/Host, not a user login, then opens a session against saved chat (`cmd/gormlin/main.go:124`; `cmd/gormlin/window.go:142-146`; `cmd/gormlin/remote_view.go:49-83,91-117`; `cmd/gormlin/remote_view_session.go:14-45`). Keep it off; require TLS, authenticated sessions and scoped resource/action authorization before enabling.

**G02 (High if enabled):** The inbound MCP HTTP tool face has a pre-routing Host/Origin gate, loopback-by-default binding policy with explicit non-loopback opt-in, and no caller authentication on the inspected listener (`internal/toolface/listener.go:15-20,33-58`; `internal/toolface/listener_gate.go:24-51`; `internal/seam/tool_face_bind.go:21-34`). Disable pilot faces or authenticate each client and scope its grants even on loopback. This is not a claim about outbound MCP authentication.

### LLM04 · [Supply Chain](https://genai.owasp.org/llm2026/llm042026-supply-chain/)

**Risk.** A desktop release integrates browser code, dependencies, providers, model routes, and optional third-party tool processes.

**Implemented, partial.** CEF is version-pinned; the macOS fetcher checks archive bytes and digests. Cached SDK checks verify a marker, selected paths and notice files, not every installed byte (`tools/cef/pin.json:2-5`; `tools/fetch-cef-macos.sh:29-61`; `tools/cef/pin.mjs:85-107`). The macOS build runs lockfile-based `npm ci`; the M365 installer embeds a lockfile and disables lifecycle scripts (`tools/build-macos.sh:33-39`; `internal/ms365mcp/install.go:36-65`). Stdio plugins are executable third-party code; the transport’s default Full policy is not a security confinement promise (`internal/mcpclient/connect_stdio.go:18-31,52-74`; `internal/sandbox/sandbox.go:118-147`).

**G06 (High):** Developer ID or ad hoc signing and verification are present; no Hardened Runtime/notary submission/stapling in the inspected script. The current artifact is reported ad hoc and not notarized, with Developer ID enrollment pending; no binary inspected (`tools/build-macos.sh:175-194,227-235`). Require signed hardened app/helper builds, a notarized stapled release, exact artifact and dependency inventory, and a clean first-launch witness.

**G07 (Critical for a web-enabled pilot):** macOS CEF startup explicitly disables CEF sandboxing. This is distinct from exec and artifact iframe confinement. The pinned Chromium `158.0.8127.89` also precedes the [December 1 upstream desktop security update](https://chromereleases.googleblog.com/2026/12/stable-channel-update-for-desktop.html); this is a version comparison, not per-CVE testing. The [candidate CEF update](https://github.com/jeffpierce/gormlin/pull/41) is not the assessed pin (`internal/browser/cef/shim_core_darwin.c:172-188,205-218`; `tools/cef/pin.json:2-5`). Require a patched artifact and witnessed effective renderer/helper isolation before untrusted browsing; signing alone does not restore it.

### LLM05 · [Data and Model Poisoning](https://genai.owasp.org/llm2026/llm052026-datamodel-poisoning/)

**Risk.** Imported or persisted content can influence later work. Embedding deployments can change behavior without a change to the configured model name. Provider training is outside this review.

**Implemented, partial.** The memory tool checks authorization and validates content shape/size before save. Automatic Palace context is labeled untrusted (`internal/tools/palacememory/family.go:57-90,109-119`; `internal/tools/palacememory/request_bounds.go:47-61`; `internal/palacecontext/service.go:51-65`).

**G09 (High for durable policy/automatic recall):** The reviewed content validator does not establish lineage or human approval for instruction-bearing records. The live embedding path sends the configured model name and explicitly clears the digest; this does not establish immutable runtime identity (`internal/tools/palacememory/request_bounds.go:47-61`; `internal/palace/embedding_http.go:142-169,182-190`). Gate durable instruction promotion, retain author/source/trust labels, approve an immutable embedding deployment, and witness quarantine/reindex/rollback.

### LLM06 · [Unbounded Consumption](https://genai.owasp.org/llm2026/llm062026-unbounded-consumption/)

**Risk.** Large inputs, retries, multiple workers and long tool chains can consume a laptop or spend money even if one request is bounded.

**Implemented, partial.** Usage summaries track calls and token counters and expose allowances. The policy layer can hold future requests on applicable money, request or elapsed-time thresholds; warn/continuation/authorization and missing-price cases matter. An allowance is not a hard aggregate cap (`internal/usage/query.go:16-28,110-135`; `internal/usage/account_allowances.go:44-76`; `internal/usage/policy.go:53-75,153-179`; `internal/usage/money_policy_admission.go:49-88`; `internal/usage/time_policy_admission.go:158-189`). Search and fetch bound queues/start rates, and overlarge tool results are refused at retention (`internal/tools/websearch/limiter.go:17-37,65-77`; `internal/tools/webfetch/gate.go:12-44`; `internal/message/toolloop_oversize.go:25-38`).

**G10 (High):** The generic tool loop explicitly has no fixed iteration cap. Fetch has bounded admission but depends on caller cancellation for the page read (`internal/message/toolloop.go:52-64,141-175`; `internal/tools/webfetch/handler.go:62-91`). Use a configurable aggregate spend/time/fan-out/byte envelope shared by parent, workers and retries, not an arbitrary universal round cap. Refuse unpriceable pilot routes or pair with hard upstream limits; verify Stop, partial failure, concurrency and occupancy on both memory bands.

### LLM07 · [Misinformation](https://genai.owasp.org/llm2026/llm072026-misinformation/)

**Risk.** Incorrect claims, omissions, or a worker’s unsupported “done” can drive engineering changes.

**Implemented, partial.** Browser answers support source links and a caveat display; host tool receipts distinguish observed, committed, refused and unknown effects. Neither proves a statement true or a change release-ready (`frontend/src/browser/BrowserAnswerMarkdown.tsx:24-52,68-83`; `internal/tools/tool_unit.go:106-141`).

**G11 (Medium, assurance):** No pilot claim or effect verification evidence was produced. Use independent test/CI evidence and exact reviewed commits rather than agent summaries; exercise false citations, omissions and false completion with labeled fixtures. Human remains release owner.

### LLM08 · [Hidden Context Exposure](https://genai.owasp.org/llm2026/llm082026-hidden-context-exposure/)

**Risk.** Content hidden from normal chat display can still reach a model: role instructions, internal tool descriptions, recovery context, and memories.

**Implemented, partial.** The reviewed OpenAI request builder uses system messages for standing-agent/host instructions and recovery. The registry’s permission checks are outside those strings, and automatic Palace context is bounded and marked untrusted (`internal/provider/openai/request.go:60-92`; `internal/tools/registry.go:185-224`; `internal/palacecontext/service.go:51-65`; `internal/palacecontext/render.go:90-119`). Hidden is not a confidentiality classification.

**G04 (High):** Source inspection did not establish that all context is suitable for each allowed provider. Keep secrets out of role/recovery context, minimize fields, enforce allowed classifications before dispatch, and verify all pilot routes using synthetic canaries. No actual leakage was observed.

### LLM09 · [Vector and Embedding Weaknesses](https://genai.owasp.org/llm2026/llm092026-vector-and-embedding-weaknesses/)

**Risk.** Incorrectly scoped retrieval can disclose or import other users’ or projects’ content; vector identity and deletion are separate boundaries.

**Implemented, partial.** Palace tools can evaluate Ask/Deny independently per database. Automatic recall separately resolves workspace/agent routing and bounds database selection (`internal/tools/permission_palace.go:35-80`; `internal/palacecontext/prepare_route.go:20-59`; `internal/palacecontext/whiff_scope.go:194-233`). Selection is not evidence of per-user/per-record authorization for all paths.

**G12 (High for shared/sensitive memory):** Withhold shared/sensitive stores until principal and trust-tier policy is verified before both tool and automatic retrieval. Test negative cross-scope canaries, export, purge/restore and approved embedder routes. G09 covers persistence and live model identity.

### LLM10 · [Improper Output Handling](https://genai.owasp.org/llm2026/llm102026-improper-output-handling/)

**Risk.** Model output is untrusted whenever another component interprets it as HTML, a command, or tool arguments.

**Implemented on reviewed paths.** Tool family dispatch selects registered actions, refuses unexpected fields and normalizes the accepted arguments. Chat and browser-answer Markdown skip raw HTML and convert images to links instead of inline image loads. Active artifact preview uses an iframe without same-origin permission, CSP, a CEF navigation hook, and a source-checked, parsed message receiver (`internal/tools/family_mount.go:91-133`; `frontend/src/shell/TranscriptMarkdown.tsx:48-66`; `frontend/src/browser/BrowserAnswerMarkdown.tsx:74-83`; `frontend/src/artifacts/ArtifactContent.tsx:26-57`; `frontend/src/shell/artifactDocument.ts:11-21`; `internal/browser/cef/shim_navigation.c:22-30`).

**No separate defect confirmed** on those Markdown/preview paths. Include malformed arguments, passive no-fetch and isolated-preview checks in the G08/G13 runtime witness. These controls neither replace CEF process sandboxing nor prove all outputs/network behavior safe; browser extensions and opened documents were not exhaustively inspected.

## NIST AI RMF 1.0 crosswalk

| Function and selected subcategories | Evidence and required pilot witness |
| --- | --- |
| **GOVERN** 1.4–1.7, 2.1, 3.2, 6.1–6.2 | G03 defines authority limits; G06–G07 inventory critical dependencies; G13 separates local receipts from a monitoring program. Assign release, privacy and incident owners; record exact artifacts, allowed model/tool suppliers, risk acceptance and periodic review/sunset. |
| **MAP** 1.1, 1.5, 2.1–2.2, 4.1–4.2 | G01–G05 and G09/G12 map inbound callers, local data, external services, delegation and persistent retrieval. G11 identifies knowledge limits. Approve actual data classes, destinations, accounts and handling constraints before live access. |
| **MEASURE** 1.1, 1.3, 2.3, 2.5–2.7, 2.10, 3.1 | Source establishes the baseline, not measured risk. Independently measure authorization/approval fidelity, no transfers or effects on agreed negative controls, no passive renderer network on tested paths, evidence coverage, cancellation/resource envelopes, and verified task correctness (G07–G08, G10–G13). Rerun when pin or policy changes. |
| **MANAGE** 1.1–1.4, 2.3–2.4, 3.1–3.2, 4.1–4.3 | Phase gates prioritize G01–G07; G09/G12 address memory isolation/recovery. Assign who revokes grants, disables a route, stops queued/active work, rolls back, and preserves evidence. Exercise controls and review residual risks before expansion. |

The Generative AI Profile also gives implementable actions: inventory model/data provenance and oversight (GV-1.6-003), identify potential sensitive-data exposure (MP-4.1-001), measure the effectiveness of security controls (MS-2.7-004), and define who escalates incidents that meet deactivation criteria (MG-2.4-002). These are proposed pilot closure activities, not satisfied controls.

### NIST AI 600-1: risk profile crosswalk

| Profile risk (`2) | Pilot treatment |
| --- | --- |
| 2.1 CBRN Information or Capabilities | Excluded use; apply approved service policies and escalation. No capability or mitigation assurance. GOVERN/MAP, G03/G13. |
| 2.2 Confabulation | Source- and outcome-verified engineer decisions, not model confidence. MEASURE, G11. |
| 2.3 Dangerous, Violent, or Hateful Content | Developer-only scope, no automatic publication, existing incident escalation. No content-filter assurance. GOVERN/MANAGE, G03/G13. |
| 2.4 Data Privacy | Approved input classes and routes; root confinement, access checks, retained data controls and privacy-safe logs. MAP/MEASURE, G01/G02/G04/G05/G12/G13. |
| 2.5 Environmental Impacts | Measure retries, utilization and redundant embedding; tokens and spend are not emissions estimates. MEASURE, G09/G10. |
| 2.6 Harmful Bias and Homogenization | No employment or consequential decision use. Sample uneven quality and accessibility; no fairness results claimed. GOVERN/MEASURE, G11/G13. |
| 2.7 Human-AI Configuration | Understandable modes, review before high-impact effects, clear release owner and verified Stop. GOVERN/MANAGE, G03/G10/G11/G13. |
| 2.8 Information Integrity | Source/trust labeling and independently verified facts and effects, no automatic publishing. MAP/MEASURE, G08/G09/G11/G12. |
| 2.9 Information Security | Verify authenticated ingress, grant enforcement, containment, egress and monitoring. MAP/MEASURE/MANAGE, G01–G10/G12/G13. |
| 2.10 Intellectual Property | Supplier/asset license inventory and approved source transmission, with generated code and attribution reviewed. GOVERN/MAP, G04/G06/G11/G13. |
| 2.11 Obscene, Degrading, and/or Abusive Content | Developer-only scope and incident escalation; no general harm-filter assurance. GOVERN/MANAGE, G03/G13. |
| 2.12 Value Chain and Component Integration | Approved/pinned dependencies, models and connectors; review updates and delegation. GOVERN/MANAGE, G03/G06/G07/G09. |

## Appendix: gaps and suggested closure

G01 and G02 depend on enablement. G11 and G13 are missing assurance evidence, not reports of exploitation. All paths/lines refer to the assessment pin.

| ID | Severity | OWASP / NIST AI RMF | Pin evidence | Suggested fix or verification |
| --- | --- | --- | --- | --- |
| G01 LAN viewer identity | High if enabled | LLM02/03 · MAP 4.2, MEASURE 2.7 | `cmd/gormlin/remote_view.go:49-83,91-117`; `cmd/gormlin/remote_view_session.go:14-45` | Disable for pilot; require TLS, authenticated sessions and scoped per-request access. |
| G02 Inbound MCP face identity | High if enabled | LLM02/03 · MAP 4.2, MEASURE 2.7 | `internal/toolface/listener.go:15-20,33-58`; `internal/toolface/listener_gate.go:24-51` | Disable or verify callers and their scoped grants even on loopback. |
| G03 User grants, delegation and high-impact approvals | High | LLM01/03/08 · GOVERN 3.2, MAP 4.2, MANAGE 2.4 | `internal/tools/tier_policy.go:83-115`; `internal/toolperm/match.go:78-109`; `internal/tools/child/family.go:161-183`; `internal/ms365mcp/config.go:13-36,48-67` | Preserve and revalidate original user grants in child/DAG work; require exact-effect confirmation for high-impact actions. |
| G04 Egress and data policy | High | LLM01/02/03/08 · MAP 4.1–4.2, MEASURE 2.10 | `internal/tools/websearch/brave.go:51-68`; `internal/tools/webfetch/handler.go:62-103`; `cmd/gormlin/browsernavigation.go:72-94`; `internal/tools/conversations/message_main.go:59-81`; `internal/egress/guard.go:106-124`; `internal/provider/openai/request.go:60-92` | Enforce destination and data rules before network, provider and cross-agent transfer; verify redirects, retention and route configuration. |
| G05 Host file read boundary | High | LLM02/03 · MAP 4.2, MEASURE 2.7 | `internal/tools/fs/delete.go:87-95`; `internal/tools/fs/read.go:73-95`; `internal/tools/tier_policy.go:83-115` | Explicit roots and at-open containment; verify symlink and platform path handling. |
| G06 Release trust | High | LLM04 · GOVERN 6.1, MANAGE 3.1 | `tools/build-macos.sh:175-194,227-235` | Sign, harden, notarize and staple; verify the exact artifact and supply-chain inventory. |
| G07 CEF sandbox and pin | Critical for web-enabled pilot | LLM04 · MEASURE 2.7, MANAGE 1.2/3.1 | `internal/browser/cef/shim_core_darwin.c:172-188,205-218`; `tools/cef/pin.json:2-5` | Patch CEF and verify renderer/helper isolation on Apple Silicon; otherwise keep browsing off. |
| G08 Provenance and abuse assurance | High | LLM01/10 · MEASURE 2.5/2.7 | `internal/untrustedcontent/frame.go:42-101`; `internal/tools/fs/read.go:163-175` | Apply provenance consistently; independently verify side-effect gates and passive rendering with inert fixtures. |
| G09 Persistent input and embedding integrity | High for durable policy/auto-recall | LLM05/09 · MAP 4.1, MEASURE 2.7, MANAGE 3.2 | `internal/tools/palacememory/request_bounds.go:47-61`; `internal/palace/embedding_http.go:142-169,182-190` | Approve durable instructions separately, pin embedder identity, and demonstrate lineage and rollback. |
| G10 Aggregate resource limits | High | LLM03/06 · MEASURE 2.6, MANAGE 2.4 | `internal/message/toolloop.go:52-64`; `internal/tools/webfetch/handler.go:62-91`; `internal/usage/money_policy_admission.go:49-88` | Bound aggregate time, spend, concurrency and volume; verify Stop and hard provider limits. |
| G11 Claim/effect verification | Medium | LLM07 · MAP 2.2, MEASURE 2.5 | `frontend/src/browser/BrowserAnswerMarkdown.tsx:68-83`; `internal/tools/tool_unit.go:106-141` | Test omissions/false completion; verify sources and CI before accepting high-impact outcomes. |
| G12 Retrieval isolation | High for shared/sensitive memory | LLM02/09 · MAP 4.2, MEASURE 2.7/2.10 | `internal/tools/permission_palace.go:35-80`; `internal/palacecontext/prepare_route.go:20-59`; `internal/palacecontext/whiff_scope.go:194-233` | Enforce principal/trust boundaries before tool and automatic reads; verify isolation and deletion. |
| G13 Pilot monitoring and incident readiness | Medium | LLM03/06/10 · GOVERN 1.5, MANAGE 4.1/4.3 | `internal/tools/tool_unit.go:61-91`; `internal/tools/permission.go:116-124`; `internal/untrustedcontent/frame.go:104-124` | Verify redacted event coverage, retention and escalation; rehearse disable/revocation and rollback. |

### Search ledger and evidence limits

These searches and production traces were restricted to the pinned checkout:

- **Identity:** `git grep -inE 'remoteListen|sameRemoteOrigin|gateRequest|bearerAllowed|secureReach|SetPermissions|PermissionTier' -- cmd/gormlin internal`. Followed viewer and MCP face entry, secure OIDC reach and tool/child permission wiring. No Entra-backed end-to-end tool grant was established; the planned gateway is not the existing outbound MCP tool family.
- **Mail and egress:** `git grep -inE 'gmail|send.?mail|email.*(approve|permission|draft)|smtp|ms365' -- internal cmd docs frontend/src`, then inspected the preset and live rule resolution. No pinned Assistant-specific mail-send approval guarantee found. Followed search/fetch/navigate and agent inbox transport to their respective destinations. Did not demonstrate parity of all redirects, subrequests, or policies across routes.
- **Files/renderers:** `git grep -nE 'func resolvePath|os.ReadFile|skipHtml|img:|artifactPreviewDocument' -- internal/tools/fs frontend/src`. Traced tiers to file and rendering behavior; no Windows junction/UNC runtime, nor all UI sinks, were tested.
- **Distribution and operations:** `git grep -inE 'notarytool|stapler|hardened.runtime|--options runtime|sbom|attestation|no_sandbox' -- tools .github internal/browser/cef` and `git grep -inE 'pii|dataloss|data.loss.prevention|dlp' -- internal cmd frontend/src docs`. Used concrete caller and configuration paths rather than treating absent search hits as proof of universal absence. Device controls, signed installer, provider retention/settings, pilot monitoring, and real account privileges remain unverified.
