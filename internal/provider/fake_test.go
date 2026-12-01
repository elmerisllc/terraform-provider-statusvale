package provider_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// fakeAPI is a small in-memory stand-in for the Status Vale management API: just enough behaviour to run the
// provider through real Terraform (slugs and addresses, custom domain pending then active, probe slots and locations,
// write-only probe headers and body, webhook secret chosen by the consumer and never returned). Response shapes follow the live API.
type fakeAPI struct {
	mu       sync.Mutex
	srv      *httptest.Server
	n        int
	products map[string]map[string]any
	services map[string]map[string]any // by id
	probes   map[string]map[string]any // by id; headers and body are kept here and never returned
	webhooks map[string]map[string]any
	// slots left per probe type; a create that needs more answers 403 plan_limit
	slots map[string]int
	// calls counts requests as "METHOD path-pattern", for tests that check what was (not) sent
	calls map[string]int
	// failNext makes the next request that matches (METHOD + space + path) answer with this status once
	failNext map[string]int
	// domainAllowance is how many custom domains the account may have (-1: unlimited, the default)
	domainAllowance int
	// secretPatches counts PATCH requests that carried a secret
	secretPatches int
}

func newFake() *fakeAPI {
	f := &fakeAPI{products: map[string]map[string]any{}, services: map[string]map[string]any{}, probes: map[string]map[string]any{}, webhooks: map[string]map[string]any{},
		domainAllowance: -1, slots: map[string]int{"standard": 10, "premium": 10}, calls: map[string]int{}, failNext: map[string]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

var knownLocations = map[string]bool{"us-east": true, "ie": true, "sg": true, "de": true}

// locationRunners says which tiers a location offers now; sg is known but has no runner.
var locationTiers = map[string]map[string]bool{"us-east": {"standard": true, "premium": true}, "ie": {"standard": true}, "de": {}, "sg": {}}

func (f *fakeAPI) problem(w http.ResponseWriter, status int, detail string, extra map[string]any, headers map[string]string) {
	w.Header().Set("Content-Type", "application/problem+json")
	for k, v := range headers {
		w.Header().Set(k, v)
	}
	w.WriteHeader(status)
	p := map[string]any{"type": "about:blank", "title": http.StatusText(status), "status": status, "detail": detail}
	for k, v := range extra {
		p[k] = v
	}
	json.NewEncoder(w).Encode(p)
}

func (f *fakeAPI) invalid(w http.ResponseWriter, pointer, detail string) {
	f.problem(w, 400, "The request body is invalid.", map[string]any{"errors": []any{map[string]any{"pointer": pointer, "detail": detail}}}, nil)
}

func (f *fakeAPI) id(prefix string) string {
	f.n++
	return fmt.Sprintf("%s%012d", prefix, f.n)
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(s string) string {
	return strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

func (f *fakeAPI) productByRef(ref string) map[string]any {
	if p, ok := f.products[ref]; ok {
		return p
	}
	for _, p := range f.products {
		if p["slug"] == ref {
			return p
		}
	}
	return nil
}

func (f *fakeAPI) productView(p map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range p {
		if k != "registered" {
			out[k] = v
		}
	}
	out["address_url"] = "https://" + p["address"].(string) + ".statusvale.test"
	out["url"] = out["address_url"]
	if d, ok := p["domain"].(string); ok && d != "" {
		status := "not_registered"
		if r, ok := p["registered"].(string); ok {
			status = r
		}
		out["domain_registration"] = map[string]any{"status": status, "ssl_status": nil, "error": nil}
		out["dns"] = map[string]any{"type": "CNAME", "name": d, "target": "cname.statusvale.test"}
		if status == "active" {
			out["url"] = "https://" + d
		}
	}
	return out
}

func (f *fakeAPI) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := strings.TrimPrefix(r.URL.Path, "/api/v1")
	seg := strings.Split(strings.Trim(p, "/"), "/")
	key := r.Method + " " + p
	f.calls[r.Method+" /"+strings.Join(patternOf(seg), "/")]++
	if st, ok := f.failNext[key]; ok {
		delete(f.failNext, key)
		f.problem(w, st, "injected failure", nil, nil)
		return
	}
	out := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	if r.Method == "GET" && p == "/probe-locations" {
		f.locations(w, r, out)
		return
	}
	if r.Header.Get("Authorization") != "Bearer sv_test" {
		f.problem(w, 401, "Missing or invalid token.", nil, nil)
		return
	}
	var body map[string]any
	if r.Body != nil {
		json.NewDecoder(r.Body).Decode(&body)
	}
	if body == nil {
		body = map[string]any{}
	}
	if seg[0] == "billing" && len(seg) == 1 && r.Method == "GET" {
		out(200, map[string]any{"open": false, "status": "none", "items": map[string]any{"domains": 0, "standard": 2, "premium": 0},
			"domains": map[string]any{"bought": 0, "free": f.domainAllowance, "allowed": f.domainAllowance, "inUse": f.domainsInUse("")}})
		return
	}
	if seg[0] != "products" {
		f.problem(w, 404, "No such endpoint.", nil, nil)
		return
	}
	m := r.Method
	switch {
	case len(seg) == 1 && m == "GET":
		list := []any{}
		for _, id := range sortedKeys(f.products) {
			list = append(list, f.productView(f.products[id]))
		}
		out(200, map[string]any{"products": list})
	case len(seg) == 1 && m == "POST":
		f.createProduct(w, body, out)
	case len(seg) >= 2:
		prod := f.productByRef(seg[1])
		if prod == nil {
			f.problem(w, 404, "No such product.", nil, nil)
			return
		}
		f.productRoutes(w, m, seg, prod, body, out)
	default:
		f.problem(w, 404, "No such endpoint.", nil, nil)
	}
}

// patternOf replaces ids in a path by placeholders so calls can be counted per route.
func patternOf(seg []string) []string {
	out := []string{}
	for i, s := range seg {
		switch {
		case i == 1 || (i == 3 && seg[2] == "services") || (i == 5 && len(seg) > 4 && seg[4] == "probes") || (i == 3 && seg[2] == "webhooks"):
			out = append(out, "{id}")
		default:
			out = append(out, s)
		}
	}
	return out
}

func sortedKeys(m map[string]map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (f *fakeAPI) locations(w http.ResponseWriter, r *http.Request, out func(int, any)) {
	list := []any{}
	cont := map[string]string{"us-east": "north-america", "ie": "europe", "de": "europe", "sg": "asia"}
	for _, id := range []string{"us-east", "ie", "de", "sg"} {
		if c := r.URL.Query().Get("continent"); c != "" && c != cont[id] {
			continue
		}
		t := locationTiers[id]
		status := "coming_soon"
		if t["standard"] || t["premium"] {
			status = "available"
		}
		list = append(list, map[string]any{"id": id, "name": strings.ToUpper(id), "description": "Location " + id, "country": "XX", "continent": cont[id],
			"tiers": map[string]any{"standard": t["standard"], "premium": t["premium"]}, "status": status})
	}
	out(200, map[string]any{"locations": list})
}

func (f *fakeAPI) domainsInUse(except string) int {
	n := 0
	for id, o := range f.products {
		if d, _ := o["domain"].(string); d != "" && id != except {
			n++
		}
	}
	return n
}

// refuseDomain answers like the live API when a new custom domain is over the allowance: 403 plan_limit, nothing changes.
func (f *fakeAPI) refuseDomain(w http.ResponseWriter, except string) bool {
	if f.domainAllowance < 0 || f.domainsInUse(except) < f.domainAllowance {
		return false
	}
	f.problem(w, 403, fmt.Sprintf("This account has %d custom domain(s) (one per active domain package) and %d are in use.", f.domainAllowance, f.domainsInUse(except)),
		map[string]any{"code": "plan_limit", "limit": "domains", "allowed": f.domainAllowance, "used": f.domainsInUse(except), "next": "https://statusvale.com/my/billing"}, nil)
	return true
}

func (f *fakeAPI) createProduct(w http.ResponseWriter, body map[string]any, out func(int, any)) {
	if d, ok := body["domain"].(string); ok && d != "" && f.refuseDomain(w, "") {
		return
	}
	name, _ := body["name"].(string)
	if name == "" {
		f.invalid(w, "/name", "Too small: expected string to have >=1 characters")
		return
	}
	slug, _ := body["slug"].(string)
	if slug == "" {
		slug = slugify(name)
	}
	address, _ := body["address"].(string)
	if address == "" {
		address = slug
	}
	for _, o := range f.products {
		if o["slug"] == slug || o["address"] == address {
			f.problem(w, 409, "A product with this slug, address or domain already exists.", nil, nil)
			return
		}
	}
	desc, _ := body["description"].(string)
	p := map[string]any{"id": f.id("prd"), "slug": slug, "name": name, "description": desc, "address": address, "domain": nil, "probe_rules": map[string]any{"confirmations": float64(2)}}
	if d, ok := body["domain"].(string); ok && d != "" {
		p["domain"] = d
		p["registered"] = "pending"
	}
	if pr, ok := body["probeRules"].(map[string]any); ok {
		p["probe_rules"] = map[string]any{"confirmations": pr["confirmations"]}
	}
	p["logo_url"], p["website_url"] = body["logoUrl"], body["websiteUrl"]
	f.products[p["id"].(string)] = p
	out(201, f.productView(p))
}

func (f *fakeAPI) productRoutes(w http.ResponseWriter, m string, seg []string, prod, body map[string]any, out func(int, any)) {
	pid := prod["id"].(string)
	switch {
	case len(seg) == 2 && m == "GET":
		out(200, f.productView(prod))
	case len(seg) == 2 && m == "PATCH":
		if v, ok := body["domain"].(string); ok && v != "" && f.refuseDomain(w, pid) {
			return
		}
		for _, k := range []string{"name", "description"} {
			if v, ok := body[k]; ok {
				prod[k] = v
			}
		}
		if v, ok := body["address"].(string); ok {
			prod["address"] = v
		}
		for k, to := range map[string]string{"logoUrl": "logo_url", "websiteUrl": "website_url"} {
			if v, ok := body[k]; ok {
				prod[to] = v
			}
		}
		if pr, ok := body["probeRules"].(map[string]any); ok {
			prod["probe_rules"] = map[string]any{"confirmations": pr["confirmations"]}
		}
		if v, ok := body["domain"]; ok {
			delete(prod, "registered")
			if v == nil {
				prod["domain"] = nil
			} else {
				prod["domain"] = v
				prod["registered"] = "pending"
			}
		}
		out(200, f.productView(prod))
	case len(seg) == 2 && m == "DELETE":
		for id, s := range f.services {
			if s["product_id"] == pid {
				delete(f.services, id)
			}
		}
		for id, s := range f.probes {
			if s["product_id"] == pid {
				delete(f.probes, id)
			}
		}
		for id, s := range f.webhooks {
			if s["product_id"] == pid {
				delete(f.webhooks, id)
			}
		}
		delete(f.products, pid)
		out(200, map[string]any{"deleted": true, "id": pid})
	case len(seg) == 4 && seg[2] == "domain" && seg[3] == "register" && m == "POST":
		if prod["domain"] == nil {
			f.problem(w, 400, "This product has no custom domain.", nil, nil)
			return
		}
		prod["registered"] = "active"
		out(200, f.productView(prod))
	case seg[2] == "services":
		f.serviceRoutes(w, m, seg, pid, body, out)
	case seg[2] == "webhooks":
		f.webhookRoutes(w, m, seg, pid, body, out)
	default:
		f.problem(w, 404, "No such endpoint.", nil, nil)
	}
}

func (f *fakeAPI) serviceRoutes(w http.ResponseWriter, m string, seg []string, pid string, body map[string]any, out func(int, any)) {
	switch {
	case len(seg) == 3 && m == "GET":
		list := []any{}
		for _, id := range sortedKeys(f.services) {
			if f.services[id]["product_id"] == pid {
				list = append(list, f.services[id])
			}
		}
		out(200, map[string]any{"services": list})
	case len(seg) == 3 && m == "POST":
		count := 0
		for _, s := range f.services {
			if s["product_id"] == pid {
				count++
			}
		}
		src, _ := body["statusSource"].(string)
		if src == "" {
			src = "self"
		}
		desc, _ := body["description"].(string)
		pos := float64(count)
		if v, ok := body["position"].(float64); ok {
			pos = v
		}
		s := map[string]any{"id": f.id("svc"), "product_id": pid, "name": body["name"], "group": body["group"], "description": desc, "status": "operational", "status_source": src, "position": pos}
		f.services[s["id"].(string)] = s
		out(201, s)
	case len(seg) >= 4:
		s := f.services[seg[3]]
		if s == nil || s["product_id"] != pid {
			f.problem(w, 404, "No such service.", nil, nil)
			return
		}
		switch {
		case len(seg) == 4 && m == "GET":
			out(200, s)
		case len(seg) == 4 && m == "PATCH":
			for _, k := range []string{"name", "group", "description", "position"} {
				if v, ok := body[k]; ok {
					s[k] = v
				}
			}
			if v, ok := body["statusSource"]; ok {
				s["status_source"] = v
			}
			out(200, s)
		case len(seg) == 4 && m == "DELETE":
			for id, p := range f.probes {
				if p["service_id"] == seg[3] {
					delete(f.probes, id)
				}
			}
			delete(f.services, seg[3])
			out(200, map[string]any{"deleted": true, "id": seg[3]})
		case seg[4] == "probes":
			f.probeRoutes(w, m, seg, s, body, out)
		default:
			f.problem(w, 404, "No such endpoint.", nil, nil)
		}
	}
}

// SetServiceStatus changes a service status behind Terraform's back (a probe or a person did it).
func (f *fakeAPI) setServiceStatus(id, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.services[id]["status"] = status
}

func (f *fakeAPI) probeView(p map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range p {
		if k == "headers" || k == "body" {
			continue
		}
		out[k] = v
	}
	names := []string{}
	if h, ok := p["headers"].(map[string]any); ok {
		for k := range h {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	out["header_names"] = names
	out["has_body"] = p["body"] != nil
	ips := map[string]any{}
	if p["type"] == "premium" {
		for _, l := range p["locations"].([]any) {
			ips[l.(string)] = []any{"203.0.113.10"}
		}
	}
	out["source_ips"] = ips
	return out
}

func (f *fakeAPI) probeRoutes(w http.ResponseWriter, m string, seg []string, svc, body map[string]any, out func(int, any)) {
	switch {
	case len(seg) == 5 && m == "POST":
		f.createProbe(w, svc, body, out)
	case len(seg) == 5 && m == "GET":
		list := []any{}
		for _, id := range sortedKeys(f.probes) {
			if f.probes[id]["service_id"] == svc["id"] {
				list = append(list, f.probeView(f.probes[id]))
			}
		}
		out(200, map[string]any{"probes": list})
	case len(seg) >= 6:
		p := f.probes[seg[5]]
		if p == nil || p["service_id"] != svc["id"] {
			f.problem(w, 404, "No such probe.", nil, nil)
			return
		}
		switch {
		case len(seg) == 6 && m == "GET":
			out(200, f.probeView(p))
		case len(seg) == 6 && m == "PATCH":
			f.patchProbe(w, p, body, out)
		case len(seg) == 6 && m == "DELETE":
			delete(f.probes, seg[5])
			out(200, map[string]any{"deleted": true, "id": seg[5]})
		case len(seg) == 7 && m == "POST" && (seg[6] == "pause" || seg[6] == "resume"):
			if seg[6] == "pause" {
				p["status"] = "paused"
			} else {
				p["status"] = "active"
			}
			out(200, f.probeView(p))
		default:
			f.problem(w, 404, "No such endpoint.", nil, nil)
		}
	}
}

func (f *fakeAPI) used(tier string) int {
	n := 0
	for _, p := range f.probes {
		if p["type"] == tier {
			n += len(p["locations"].([]any))
		}
	}
	return n
}

// check applies the tier rules the live API applies to the merged probe (a subset, enough for the tests).
func (f *fakeAPI) check(w http.ResponseWriter, tier string, p map[string]any) bool {
	if tier == "standard" {
		if h, ok := p["headers"].(map[string]any); ok && len(h) > 0 {
			f.invalid(w, "/headers", "standard probes cannot set headers (premium only)")
			return false
		}
		if p["body"] != nil {
			f.invalid(w, "/body", "standard probes cannot send a body (premium only)")
			return false
		}
		if v, _ := p["interval"].(float64); v != 300 {
			f.invalid(w, "/interval", "standard probes run every 300 seconds")
			return false
		}
		if e, ok := p["expect"].(map[string]any); ok && e["max_ms"] != nil {
			f.invalid(w, "/expect/maxMs", "standard probes cannot set maxMs (premium only)")
			return false
		}
	}
	return true
}

func (f *fakeAPI) createProbe(w http.ResponseWriter, svc, body map[string]any, out func(int, any)) {
	tier, _ := body["type"].(string)
	locs, _ := body["locations"].([]any)
	if tier != "standard" && tier != "premium" || len(locs) == 0 {
		f.invalid(w, "/type", "type and locations are required")
		return
	}
	for _, l := range locs {
		if !knownLocations[l.(string)] {
			f.problem(w, 422, fmt.Sprintf("Unknown location %q. List the valid values with GET /api/v1/probe-locations.", l), map[string]any{"code": "unknown_location", "location": l}, nil)
			return
		}
	}
	p := map[string]any{"id": f.id("prb"), "product_id": svc["product_id"], "service_id": svc["id"], "type": tier, "locations": locs, "status": "active"}
	get := func(k string, def any) any {
		if v, ok := body[k]; ok && v != nil {
			return v
		}
		return def
	}
	url, _ := body["url"].(string)
	name := get("name", strings.TrimPrefix(strings.TrimPrefix(url, "https://"), "http://"))
	if i := strings.IndexAny(name.(string), "/"); i >= 0 && body["name"] == nil {
		name = name.(string)[:i]
	}
	p["name"], p["url"], p["method"], p["interval"] = name, url, get("method", "GET"), get("interval", float64(300))
	p["timeout"], p["retries"], p["retry_delay"], p["follow_redirects"] = get("timeout", float64(10)), get("retries", float64(0)), get("retryDelay", float64(1)), get("followRedirects", float64(3))
	p["headers"], p["body"] = get("headers", map[string]any{}), body["body"]
	e, _ := body["expect"].(map[string]any)
	status := []any{"200-399"}
	if s, ok := e["status"].([]any); ok {
		status = s
	}
	p["expect"] = map[string]any{"status": status, "body_contains": e["bodyContains"], "body_matches": e["bodyMatches"], "max_ms": e["maxMs"]}
	if !f.check(w, tier, p) {
		return
	}
	// location problems come after field validation, and nothing is created when any fails (atomic)
	for _, l := range locs {
		if !locationTiers[l.(string)][tier] {
			f.problem(w, 503, "Location not available. Try again later.", map[string]any{"code": "location_unavailable", "location": l}, map[string]string{"Retry-After": "3600"})
			return
		}
	}
	if need := len(locs); f.used(tier)+need > f.slots[tier] {
		f.problem(w, 403, fmt.Sprintf("Not enough %s probe slots: this needs %d, %d of %d are in use. Each probe in each location uses one slot.", tier, need, f.used(tier), f.slots[tier]),
			map[string]any{"code": "plan_limit", "tier": tier}, nil)
		return
	}
	f.probes[p["id"].(string)] = p
	out(201, f.probeView(p))
}

func (f *fakeAPI) patchProbe(w http.ResponseWriter, p, body map[string]any, out func(int, any)) {
	if _, has := body["type"]; has {
		f.invalid(w, "/type", "Unrecognized key")
		return
	}
	merged := map[string]any{}
	for k, v := range p {
		merged[k] = v
	}
	for src, dst := range map[string]string{"name": "name", "url": "url", "method": "method", "interval": "interval", "timeout": "timeout", "retries": "retries", "retryDelay": "retry_delay", "followRedirects": "follow_redirects", "headers": "headers", "body": "body"} {
		if v, ok := body[src]; ok {
			merged[dst] = v
		}
	}
	if e, ok := body["expect"].(map[string]any); ok {
		old := p["expect"].(map[string]any)
		ne := map[string]any{"status": old["status"], "body_contains": old["body_contains"], "body_matches": old["body_matches"], "max_ms": old["max_ms"]}
		if v, ok := e["status"]; ok {
			ne["status"] = v
		}
		for src, dst := range map[string]string{"bodyContains": "body_contains", "bodyMatches": "body_matches", "maxMs": "max_ms"} {
			if v, ok := e[src]; ok {
				ne[dst] = v
			}
		}
		merged["expect"] = ne
	}
	if !f.check(w, p["type"].(string), merged) {
		return
	}
	for k, v := range merged {
		p[k] = v
	}
	out(200, f.probeView(p))
}

// webhookView never contains the secret, as in the live API (the consumer chooses it and it is never returned).
func (f *fakeAPI) webhookView(wh map[string]any, _ string) map[string]any {
	out := map[string]any{}
	for k, v := range wh {
		if k != "secret" {
			out[k] = v
		}
	}
	return out
}

var secretRE = regexp.MustCompile(`^\S{16,200}$`)

// secrets returns the secret the fake API holds for a webhook (what a receiver would be told).
func (f *fakeAPI) secretOf(id string) string {
	s, _ := f.webhooks[id]["secret"].(string)
	return s
}

func (f *fakeAPI) webhookRoutes(w http.ResponseWriter, m string, seg []string, pid string, body map[string]any, out func(int, any)) {
	switch {
	case len(seg) == 3 && m == "POST":
		url, _ := body["url"].(string)
		if !strings.HasPrefix(url, "https://") {
			f.invalid(w, "/url", "must be an https URL")
			return
		}
		n := 0
		for _, o := range f.webhooks {
			if o["product_id"] == pid {
				n++
			}
		}
		if n >= 10 {
			f.problem(w, 400, "At most 10 webhooks per page.", nil, nil)
			return
		}
		secret, _ := body["secret"].(string)
		if !secretRE.MatchString(secret) {
			f.invalid(w, "/secret", "secret must be 16 to 200 characters without whitespace")
			return
		}
		events := body["events"]
		if events == nil {
			events = []any{"service.status_changed"}
		}
		enabled := true
		if v, ok := body["enabled"].(bool); ok {
			enabled = v
		}
		id := f.id("whk_")
		wh := map[string]any{"id": id, "product_id": pid, "url": url, "events": events, "enabled": enabled, "secret": secret,
			"deliveries": map[string]any{"sent": 0, "failed": 0, "consecutive_failures": 0}, "last_delivery": nil}
		f.webhooks[id] = wh
		out(201, f.webhookView(wh, secret))
	case len(seg) == 3 && m == "GET":
		list := []any{}
		for _, id := range sortedKeys(f.webhooks) {
			if f.webhooks[id]["product_id"] == pid {
				list = append(list, f.webhookView(f.webhooks[id], ""))
			}
		}
		out(200, map[string]any{"webhooks": list})
	case len(seg) == 4:
		wh := f.webhooks[seg[3]]
		if wh == nil || wh["product_id"] != pid {
			f.problem(w, 404, "No such webhook.", nil, nil)
			return
		}
		switch m {
		case "GET":
			out(200, f.webhookView(wh, ""))
		case "PATCH":
			if s, ok := body["secret"]; ok {
				str, _ := s.(string)
				if !secretRE.MatchString(str) {
					f.invalid(w, "/secret", "secret must be 16 to 200 characters without whitespace")
					return
				}
				wh["secret"] = str
				f.secretPatches++
			}
			for _, k := range []string{"url", "events", "enabled"} {
				if v, ok := body[k]; ok {
					wh[k] = v
				}
			}
			if wh["enabled"] == true {
				delete(wh, "disabled_reason")
			}
			out(200, f.webhookView(wh, ""))
		case "DELETE":
			delete(f.webhooks, seg[3])
			out(200, map[string]any{"deleted": true, "id": seg[3]})
		default:
			f.problem(w, 404, "No such endpoint.", nil, nil)
		}
	default:
		f.problem(w, 404, "No such endpoint.", nil, nil)
	}
}

// disableWebhook switches a webhook off behind Terraform's back, as the API does after 30 failed deliveries.
func (f *fakeAPI) disableWebhook(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	wh := f.webhooks[id]
	wh["enabled"] = false
	wh["disabled_reason"] = "The last 30 deliveries failed."
	wh["last_delivery"] = map[string]any{"at": "2026-11-27T10:00:00.000Z", "delivery_id": "whd_1", "state": "failed", "attempt": 6, "http_status": 500, "error": nil}
}
