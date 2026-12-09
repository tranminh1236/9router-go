package chat

import (
	"9router/proxy/internal/db"
	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/log"
	"9router/proxy/internal/middleware"
	"9router/proxy/internal/models"
	"9router/proxy/internal/providers"
	"9router/proxy/internal/thinking"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

// SentinelDenyAll aliases db.SentinelDenyAll.
const SentinelDenyAll = db.SentinelDenyAll

// ErrPolicyUnavailable is the typed 503 indicating policy storage or repo failure.
type ErrPolicyUnavailable struct {
	Message string
}

func (e *ErrPolicyUnavailable) Error() string {
	return e.Message
}

// IsPolicyUnavailable reports whether err is ErrPolicyUnavailable.
func IsPolicyUnavailable(err error) bool {
	var target *ErrPolicyUnavailable
	return errors.As(err, &target)
}

// ErrModelNotAllowed is the typed 403 the handlers translate. Callers match it
// with errors.As; it is deliberately distinct from a resolution failure, which
// is a 400 and means "no such model" rather than "not yours".
type ErrModelNotAllowed struct {
	Model string
}

func (e *ErrModelNotAllowed) Error() string {
	return "model not permitted for this API key: " + e.Model
}

// IsModelNotAllowed reports whether err is the typed access denial.
func IsModelNotAllowed(err error) bool {
	var target *ErrModelNotAllowed
	return errors.As(err, &target)
}

// modelAccessPolicy keeps Node entries separate from Go glob and deny rules.
type modelAccessPolicy struct {
	patterns       []string
	nodeRestricted bool
	nodeEntries    []string
	nodeCombos     map[string]bool
}

func (h *ChatHandler) effectiveAllowedModels(key *models.APIKey) (*modelAccessPolicy, error) {
	if key == nil || key.ID == "" {
		return nil, nil
	}
	return h.loadModelAccessPolicy(key.ID, key.PlanID)
}

func (h *ChatHandler) loadModelAccessPolicy(keyID string, planID *string) (*modelAccessPolicy, error) {
	unavailable := &ErrPolicyUnavailable{Message: "Policy service temporarily unavailable"}
	if h == nil || h.Repo == nil {
		return nil, unavailable
	}
	patterns, restricted, entries, err := h.Repo.ReadKeyModelAccess(keyID)
	if err == nil && restricted {
		policy := &modelAccessPolicy{nodeRestricted: true, nodeCombos: make(map[string]bool)}
		if len(entries) == 0 {
			return policy, nil
		}
		combos, comboErr := h.Repo.GetCombos()
		if comboErr != nil {
			log.Error("chat", "combo access policy read failed", "error", comboErr)
			return nil, unavailable
		}
		comboNames := make(map[string]bool, len(combos))
		for _, combo := range combos {
			comboNames[strings.ToLower(combo.Name)] = true
		}
		for _, entry := range entries {
			name := strings.ToLower(entry)
			if comboNames[name] {
				policy.nodeCombos[name] = true
			} else {
				policy.nodeEntries = append(policy.nodeEntries, entry)
			}
		}
		return policy, nil
	}
	if err == nil {
		patterns, err = h.withPlanPatterns(keyID, planID, patterns)
	}
	if err != nil {
		log.Error("chat", "model access policy read failed", "error", err, "apiKeyId", keyID)
		return nil, unavailable
	}
	if len(patterns) == 0 {
		return nil, nil
	}
	return &modelAccessPolicy{patterns: patterns}, nil
}

func (h *ChatHandler) allowedModelPatterns(keyID string) *modelAccessPolicy {
	if keyID == "" {
		return nil
	}
	policy, err := h.loadModelAccessPolicy(keyID, nil)
	if err != nil {
		return &modelAccessPolicy{patterns: []string{SentinelDenyAll}}
	}
	return policy
}

type modelAccessTarget struct {
	provider string
	model    string
	combo    string
}

func (h *ChatHandler) accessTarget(ctx context.Context, requested string, providerOnly bool) modelAccessTarget {
	info, err := h.resolveModelForRequest(ctx, providerPreferences{}, requested)
	if err == nil && info != nil && len(info.ComboModels) > 0 {
		name, _ := thinking.ParseSuffix(stripModelContextMarker(requested))
		return modelAccessTarget{combo: name}
	}
	if providerOnly && err == nil && info != nil {
		return modelAccessTarget{provider: info.Provider}
	}
	if err != nil || info == nil || info.Provider == "" || info.Model == "" {
		return modelAccessTarget{}
	}
	return modelAccessTarget{provider: info.Provider, model: info.Model}
}

func (h *ChatHandler) targetAllowed(ctx context.Context, policy *modelAccessPolicy, requested string, providerOnly bool) bool {
	if policy == nil {
		// Keep model resolution at admission even for unrestricted keys. The
		// dispatch memo carries this lookup forward before per-attempt provider
		// state can change which layer records a node refusal.
		if requested != "" && h != nil {
			_, _ = h.resolveModelForRequest(ctx, providerPreferences{}, requested)
		}
		return true
	}
	if !policy.nodeRestricted {
		return modelAllowed(policy.patterns, h.accessCandidatesCtx(ctx, requested)...)
	}
	return h.nodeTargetAllowed(ctx, policy, h.accessTarget(ctx, requested, providerOnly))
}

func (h *ChatHandler) nodeTargetAllowed(ctx context.Context, policy *modelAccessPolicy, target modelAccessTarget) bool {
	if target.combo != "" {
		return policy.nodeCombos[strings.ToLower(target.combo)]
	}
	if target == (modelAccessTarget{}) {
		return false
	}
	providerOnly := target.provider != "" && target.model == ""
	for _, entry := range policy.nodeEntries {
		var allowed modelAccessTarget
		if providerOnly && !strings.Contains(entry, "/") {
			allowed.provider = resolveProviderAlias(entry)
		} else if !providerOnly {
			allowed = h.accessTarget(ctx, entry, false)
		}
		if strings.EqualFold(target.combo, allowed.combo) &&
			strings.EqualFold(target.provider, allowed.provider) &&
			strings.EqualFold(target.model, allowed.model) {
			return true
		}
	}
	return false
}

// withPlanPatterns widens a key's allowlist with the patterns its plan grants.
//
// The two sides are UNIONED, so the result can only ever add a model, never
// take one away: a plan names what every key on it may call, and the key's own
// rows are how an operator widens that for this one key. An empty list on
// either side contributes nothing, which keeps "no plan" and "no allowlist"
// both reading as "no constraint".
//
// planID may be nil when the caller holds only a key id, in which case the
// plan is fetched with one joined query. A caller that already holds the key
// passes its plan id: an empty one — every key minted before F-3 — skips that
// query entirely, so the common case pays nothing extra.
//
// A failed plan read returns an error rather than an empty plan: the union is
// then unknown, and returning the own rows alone would drop the plan's grant
// without saying so. A key whose only rows came from its plan would read as
// unrestricted, which is the fail-open the caller has to be able to refuse.
//
// A plan that simply does not exist is not an error: a key can name a plan
// that was deleted after the key was pointed at it, and such a key grants
// nothing beyond its own rows.
func (h *ChatHandler) withPlanPatterns(keyID string, planID *string, own []string) ([]string, error) {
	if h.Repo == nil {
		return own, nil
	}
	var planPatterns []string
	if planID != nil && strings.TrimSpace(*planID) != "" {
		plan, err := h.Repo.GetPlan(strings.TrimSpace(*planID))
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				// The plan row is gone, or the database predates the
				// plans table: the key's own rows are all that is
				// left, and that is not a failure.
				return own, nil
			}
			if errors.Is(err, db.ErrNoPlansTable) {
				// A database without the plans table cannot have a
				// key on a plan.
				return own, nil
			}
			return nil, err
		}
		planPatterns = plan.AllowedModels
	} else if planID == nil {
		// The caller holds only a key id, so the plan id is unknown: one joined
		// read answers it. A caller that passed a known-empty plan id is not
		// here, so a key with no plan skips this query entirely.
		plans, err := h.Repo.GetPlansForKeys([]string{keyID})
		if err != nil {
			if errors.Is(err, db.ErrNoPlansTable) {
				// A database created before F-3 has no plans table, and
				// a key in it cannot be on a plan.
				return own, nil
			}
			return nil, err
		}
		planPatterns = plans[keyID].AllowedModels
	}
	if len(planPatterns) == 0 {
		return own, nil
	}
	return unionModelPatterns(own, planPatterns), nil
}

// unionModelPatterns merges two allowlists in stable order, dropping
// duplicates and blanks. Either side may be nil, which means "no constraint"
// and therefore contributes nothing.
func unionModelPatterns(a, b []string) []string {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, m := range list {
			m = strings.TrimSpace(m)
			if m == "" || seen[m] {
				continue
			}
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// modelAllowed is the single allow/deny decision.
//
// An empty pattern set — or one holding nothing but blanks — means "no
// allowlist configured" and allows everything, which is what keeps every key
// minted before this feature behaving exactly as it did.
//
// Otherwise the set is parsed into an allowlist and a deny list (#365):
//
//   - `!term` / `-term` entries deny. A deny always wins, even over a positive
//     rule that would have allowed the same model.
//   - A set with no positive entry at all is deny-only: everything not named is
//     allowed, which is how an operator excludes one model without having to
//     enumerate the rest of the catalogue.
//   - Positive entries match as allowlist globs (`*claude*`, `oc/*`), see
//     providers.MatchAllowPattern.
//
// candidates carries both spellings of the same model — the bare id and the
// `provider/model` form — because a client may request either and an operator
// may write the allowlist as either. Deny terms are checked against every
// spelling, so `-haiku` cannot be dodged by requesting the provider-qualified
// id.
func modelAllowed(patterns []string, candidates ...string) bool {
	allows, denies, entries := parseAllowRules(patterns)
	if entries == 0 {
		return true
	}
	for _, deny := range denies {
		for _, candidate := range candidates {
			if providers.MatchDenyEntry(deny, candidate) {
				return false
			}
		}
	}
	if len(allows) == 0 {
		// Deny-only: open except what was denied above.
		return true
	}
	for _, pattern := range allows {
		for _, candidate := range candidates {
			if providers.MatchAllowPattern(pattern, candidate) {
				return true
			}
		}
	}
	return false
}

// parseAllowRules splits an allowlist into its positive patterns and its deny
// terms, and reports how many non-blank entries the list held.
//
// entries counts positives and denies together: it is what distinguishes "no
// allowlist" from "a deny-only allowlist", and only the caller can make that
// call because only the caller knows the list came from a key's policy.
func parseAllowRules(patterns []string) (allows, denies []string, entries int) {
	allows = make([]string, 0, len(patterns))
	denies = make([]string, 0, len(patterns))
	for _, pattern := range patterns {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			continue
		}
		if term, ok := providers.IsDenyEntry(pattern); ok {
			denies = append(denies, term)
			entries++
			continue
		}
		allows = append(allows, pattern)
		entries++
	}
	return allows, denies, entries
}

// accessCandidates returns the id spellings a request for modelID can arrive
// as, plus the provider-qualified form resolveModel arrives at, so an
// allowlist written as `gpt-4o` covers an `openai/gpt-4o` call and vice versa.
// It only READS the resolved provider, for matching; it never substitutes one.
func (h *ChatHandler) accessCandidates(modelID string) []string {
	return h.accessCandidatesCtx(context.Background(), modelID)
}

// checkModelAccess is the dispatch gate. Callers run it after the bypass path
// (synthetic warmup/keepalive traffic never reaches a provider and so is never
// a real access request) and before any connection selection.
func (h *ChatHandler) checkModelAccess(key *models.APIKey, modelID string) error {
	return h.checkModelAccessCtx(context.Background(), key, modelID)
}

// writeModelAccessError maps a gate error onto the wire: a policy failure is 503,
// a typed denial is 403, anything else is a 400.
//
// The 403 envelope comes from the shared writer (handlerutil.WriteJSONError),
// so its type and code are permission_error / insufficient_quota — the same
// pair upstream's ERROR_TYPES[403] produces (open-sse/config/errorConfig.js).
// The message is upstream's exact client-facing sentence, so it names the
// model the client asked for and nothing else — never the key name and never
// the key's allow list.
//
// The 503 policy failure keeps its own shape: it is not an upstream status,
// so it carries a code of its own rather than the status-derived one.
func writeModelAccessError(w http.ResponseWriter, err error) {
	if IsPolicyUnavailable(err) {
		handlerutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": map[string]string{
				"message": "Policy service temporarily unavailable",
				"type":    "api_error",
				"code":    "policy_unavailable",
			},
		})
		return
	}
	// errors.As and IsModelNotAllowed ask the same question of the same
	// error type, so this is the same verdict the 403 branch used to get —
	// but the typed error is unwrapped HERE, and the unwrap result is
	// checked, so the branch cannot dereference a nil pointer.
	var denied *ErrModelNotAllowed
	if errors.As(err, &denied) {
		handlerutil.WriteJSONError(w, http.StatusForbidden, modelAccessDeniedMessage(denied.Model))
		return
	}
	handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
}

// modelAccessDeniedMessage is the client-facing sentence for a model-access
// denial. It reproduces upstream decolua/9router's
// `keyAccessDeniedMessage(requested)` from
// src/shared/constants/keyAccess.js verbatim:
//
//	export function keyAccessDeniedMessage(requested) {
//	  return `This API key is not allowed to use model "${requested}"`;
//	}
//
// Upstream calls it at src/sse/services/keyAccess.js:115 and sends it through
// errorResponse(FORBIDDEN, ...) -> buildErrorBody -> ERROR_TYPES[403]
// (open-sse/config/errorConfig.js) = {type: permission_error, code:
// insufficient_quota}. The model is interpolated raw, so it is quoted with
// double quotes and never escaped.
func modelAccessDeniedMessage(model string) string {
	return `This API key is not allowed to use model "` + model + `"`
}

// enforceModelAccess runs the gate for the calling key and writes the response
// itself when the request must not proceed. It reports whether dispatch may
// continue. Every model-taking entrypoint calls this as its first action after
// the bypass check.
func (h *ChatHandler) enforceModelAccess(w http.ResponseWriter, r *http.Request, modelID string) bool {
	// A gateway-executed tool call (the hosted-web loop) re-enters the media
	// lane on behalf of a request whose key already passed this gate; the
	// synthesized request carries no credential of its own. The marker is set
	// only by in-process code, never from an inbound header.
	if handlerutil.IsInternalTool(r.Context()) {
		return true
	}
	return h.enforceAccess(w, r, modelID, false, modelAccessTarget{})
}

// EnforceProviderAccess applies the same policy to provider-as-model routes.
func (h *ChatHandler) EnforceProviderAccess(w http.ResponseWriter, r *http.Request, provider string) bool {
	if handlerutil.IsInternalTool(r.Context()) {
		return true
	}
	return h.enforceAccess(w, r, provider, true, modelAccessTarget{})
}

// EnforceResolvedModelAccess checks the actual target of a fixed-provider lane.
func (h *ChatHandler) EnforceResolvedModelAccess(w http.ResponseWriter, r *http.Request, provider, model string) bool {
	return h.enforceAccess(w, r, provider+"/"+model, false, modelAccessTarget{provider: provider, model: model})
}

func (h *ChatHandler) enforceAccess(w http.ResponseWriter, r *http.Request, modelID string, providerOnly bool, resolved modelAccessTarget) bool {
	ctx := withRequestMemos(r.Context())
	policy, err := h.allowedModelsForRequest(ctx, requestKey(r))
	if err == nil {
		var allowed bool
		if policy != nil && policy.nodeRestricted && resolved.provider != "" {
			allowed = resolved.model != "" && h.nodeTargetAllowed(ctx, policy, resolved)
		} else {
			allowed = h.targetAllowed(ctx, policy, modelID, providerOnly)
		}
		if !allowed {
			err = &ErrModelNotAllowed{Model: modelID}
		}
	}
	if err == nil {
		return true
	}
	if IsModelNotAllowed(err) {
		log.Info("chat", "model denied by api key allowlist", "model", modelID)
	}
	writeModelAccessError(w, err)
	return false
}

// EnforceModelAccess is the exported entry to the same gate
// enforceModelAccess applies inside the chat lane. The media endpoints call
// it: they sit behind the same RequireApiKey middleware, so a restricted key
// that reached them unauthenticated-in-policy was being served anyway. Sharing
// the one decision function is what keeps a model an operator allowed to be
// the same model a client can actually reach, whichever endpoint it uses.
func (h *ChatHandler) EnforceModelAccess(w http.ResponseWriter, r *http.Request, modelID string) bool {
	return h.enforceModelAccess(w, r, modelID)
}

// filterModelsByAccess narrows a published model list to what the calling key
// may dispatch. It reads the allowlist through effectiveAllowedModels — the
// same loader checkModelAccess uses — so the two cannot disagree.
func (h *ChatHandler) filterModelsByAccess(r *http.Request, key *models.APIKey, data []ModelInfoObject) ([]ModelInfoObject, error) {
	ctx := withRequestMemos(r.Context())
	policy, err := h.allowedModelsForRequest(ctx, key)
	if err != nil {
		return nil, err
	}
	if policy == nil {
		return data, nil
	}
	out := make([]ModelInfoObject, 0, len(data))
	for _, m := range data {
		if !policy.nodeRestricted {
			if modelAllowed(policy.patterns, modelEntryCandidates(m)...) {
				out = append(out, m)
			}
			continue
		}
		target := h.accessTarget(ctx, m.ID, m.ID == m.OwnedBy)
		if m.OwnedBy == "combo" {
			target = modelAccessTarget{combo: m.ID}
		} else if !strings.Contains(m.ID, "/") && m.OwnedBy != "" && m.ID != m.OwnedBy {
			target = h.accessTarget(ctx, m.OwnedBy+"/"+m.ID, false)
		}
		if h.nodeTargetAllowed(ctx, policy, target) {
			out = append(out, m)
		}
	}
	return out, nil
}

// modelEntryCandidates returns the id spellings a listing entry can be
// requested by, so listing applies the same match dispatch would. A combo
// publishes its name as the id; it is a model id in its own right and is
// matched on that name, never re-derived from its seats — expanding a combo
// here would be policy deciding routing.
func modelEntryCandidates(m ModelInfoObject) []string {
	owner := strings.TrimSpace(m.OwnedBy)
	if owner == "" || owner == "combo" {
		return []string{m.ID}
	}
	return []string{m.ID, owner + "/" + m.ID}
}

// kindEntriesAsModelInfo projects the kind listing's own entry shape onto the
// shared ModelInfoObject the access filter operates on. The provider-kind
// entries are keyed by their provider id, which is both the id and the owner.
func kindEntriesAsModelInfo(data []map[string]any) []ModelInfoObject {
	out := make([]ModelInfoObject, 0, len(data))
	for _, entry := range data {
		id, _ := entry["id"].(string)
		owner, _ := entry["owned_by"].(string)
		if owner == "" {
			owner = id
		}
		out = append(out, ModelInfoObject{ID: id, Object: "model", OwnedBy: owner})
	}
	return out
}

// kindEntriesFromModelInfo is the inverse projection, keeping only what the
// kind endpoint publishes (its own id, kind, owner, endpoint and created
// stamp). Entries the filter dropped never come back.
func kindEntriesFromModelInfo(data []ModelInfoObject, kind string, created int64) []map[string]any {
	out := make([]map[string]any, 0, len(data))
	for _, m := range data {
		entryKind, endpoint := kind, kindEndpoint(kind)
		// The web listing is the one kind that publishes two lanes under one
		// request, so its per-entry kind and endpoint come from the entry
		// itself (`<alias>/search`, `<alias>/fetch`) rather than from the
		// requested kind.
		if kind == "web" {
			switch {
			case strings.HasSuffix(m.ID, "/search"):
				entryKind, endpoint = "webSearch", "/v1/search"
			case strings.HasSuffix(m.ID, "/fetch"):
				entryKind, endpoint = "webFetch", "/v1/web/fetch"
			}
		}
		out = append(out, map[string]any{
			"id":       m.ID,
			"object":   "model",
			"kind":     entryKind,
			"owned_by": m.OwnedBy,
			"endpoint": endpoint,
			"created":  created,
		})
	}
	return out
}

// kindEndpoint is the route the kind listing advertises for a kind. It is the
// same table HandleModelsByKind used inline, hoisted so the filtered rebuild
// cannot drift from the unfiltered one.
func kindEndpoint(kind string) string {
	switch kind {
	case "web":
		return "/v1/search"
	case "image":
		return "/v1/images/generations"
	case "tts":
		return "/v1/audio/speech"
	case "stt":
		return "/v1/audio/transcriptions"
	case "embedding":
		return "/v1/embeddings"
	case "rerank":
		return "/v1/rerank"
	case "systemone":
		return "/v1/systemone"
	default:
		return "/v1/chat/completions"
	}
}

// requestKey returns the authenticated key for a request, or nil on a route
// with no API-key middleware.
func requestKey(r *http.Request) *models.APIKey {
	if r == nil {
		return nil
	}
	return middleware.GetAuthenticatedApiKey(r)
}
