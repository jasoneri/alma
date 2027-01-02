package acphost

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/ai/acp"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

// AgentSaidError is an error Node marks acpAgentSaid: why the agent could
// not start, or what it said when it would not, the whole answer.
type AgentSaidError struct{ Msg string }

func (e *AgentSaidError) Error() string { return e.Msg }

// AcpAgentSaid marks the error for callers that do not import this package.
func (e *AgentSaidError) AcpAgentSaid() bool { return true }

// Why a discovery failed, for the client to say what to do about it.
const (
	ReasonNoProgram = "no_program" // the command isn't on this computer
	ReasonSignIn    = "sign_in"    // the agent runs, and wants a sign-in
	ReasonDownload  = "download"   // npm couldn't fetch the agent
	ReasonTimeout   = "timeout"    // no answer
	ReasonExited    = "exited"     // the agent ended, or said no
)

// discoverError is a failed discovery with its reason.
type discoverError struct {
	error
	reason string
}

func (e *discoverError) Unwrap() error { return e.error }

// AcpReason is why, for callers that do not import this package.
func (e *discoverError) AcpReason() string { return e.reason }

var (
	signInRE = lazyre.New(`(?i)auth(entication|orization)? (is )?required|not (signed|logged) in|please (sign|log) ?in|unauthorized`)
	npmNetRE = lazyre.New(`(?i)npm (err!|error|warn)[^\n]*(ENOTFOUND|EAI_AGAIN|ETIMEDOUT|ECONNREFUSED|ECONNRESET|EHOSTUNREACH|ENETUNREACH|ERR_SOCKET_TIMEOUT|EPROTO|CERT_|self[- ]signed|E[45]\d\d\b|network)`)
)

func discoverReason(err error, stderr string, timedOut bool) string {
	var spawn *acp.SpawnError
	var re *acp.RequestError
	var exited *acp.ExitedError
	if errors.As(err, &exited) && exited.Stderr != "" {
		stderr = exited.Stderr
	}
	switch {
	case errors.As(err, &spawn):
		return ReasonNoProgram
	case errors.As(err, &re) && (re.Code == -32000 || signInRE.MatchString(re.Detail())):
		return ReasonSignIn
	case npmNetRE.MatchString(stderr):
		return ReasonDownload
	case timedOut:
		return ReasonTimeout
	}
	return ReasonExited
}

// DiscoverSession is fetchProviderModels' ACP discovery (G442): a throwaway
// agent's session/new answer, as JSON, the agent ended. The error is what
// Node's catch reads: an *AgentSaidError, else the message (a JSON-RPC
// error's with its detail, the timeout's).
//
// Each try has acpInitTimeoutMs, and longer while npx is still downloading:
// the limit used to end the first start of Codex, 180 MB, on most
// connections, and the next try began it from nothing. An npx launch that
// ends without an answer is tried again after its cache is purged, then the
// other ways (acpsession's AcpFallbacks); one that answered is not.
func (h *Host) DiscoverSession(ctx context.Context, l ProbeLaunch) ([]byte, error) {
	timeout := l.Timeout
	if timeout <= 0 {
		timeout = time.Duration(acpsession.AcpInitTimeoutMs(l.Launcher)) * time.Millisecond
	}
	var dl *acpsession.NpxDownload
	if l.Launcher == "npx" {
		dl = h.mgr.NpxDownload()
	}
	ways := append([]acpsession.AcpFallback{{SpawnableCommand: acpsession.SpawnableCommand{Command: l.Command, Args: l.Args}}}, l.Fallbacks...)
	purged := false
	for {
		l.Command, l.Args = ways[0].Command, ways[0].Args
		b, tail, timedOut, err := h.discoverOnce(ctx, l, timeout, dl)
		reason := ""
		if err != nil {
			reason = discoverReason(err, tail, timedOut)
		}
		// An agent that asks for a sign-in was started too.
		if ways[0].Worked != nil && (err == nil || reason == ReasonSignIn) {
			ways[0].Worked()
		}
		if err == nil {
			return b, nil
		}
		failed := &discoverError{discoverFailure(l.AcpCommand, err, tail, timedOut), reason}
		if dl == nil || ctx.Err() != nil || reason == ReasonSignIn || timedOut && dl.Bytes() > 0 {
			return nil, failed
		}
		purge := func() bool {
			ok := !purged && l.Purge != nil && l.Purge()
			purged = true
			return ok
		}
		switch {
		case l.Proxy != "" && (reason == ReasonDownload || timedOut):
			h.d.Log("[ACP] Discovery failed for %q; trying without the proxy: %v", l.AcpCommand, err)
			l.Proxy = ""
		case reason != ReasonNoProgram && purge():
			h.d.Log("[ACP] Discovery failed for %q; purged the npx cache, trying again: %v", l.AcpCommand, err)
		case reason != ReasonDownload && !timedOut && len(ways) > 1:
			h.d.Log("[ACP] Discovery failed for %q; trying another npx: %v", l.AcpCommand, err)
			ways = ways[1:]
		default:
			return nil, failed
		}
	}
}

// discoverOnce is one try: the session's answer, else the error, what the
// agent wrote to stderr, and whether the try ran out of time.
func (h *Host) discoverOnce(ctx context.Context, l ProbeLaunch, timeout time.Duration, dl *acpsession.NpxDownload) ([]byte, string, bool, error) {
	tail := &stderrBuf{}
	var w io.Writer = tail
	if h.d.Stderr != nil {
		w = io.MultiWriter(h.d.Stderr, tail)
	}
	env := h.mgr.LaunchEnv(l.Command, l.Args, l.APIEnv)
	if l.Proxy != "" {
		env["npm_config_proxy"], env["npm_config_https_proxy"] = l.Proxy, l.Proxy
	}
	p := acp.NewProvider(acp.Settings{
		Command: l.Command, Args: l.Args, Env: env,
		Session:      jsjson.Obj("cwd", l.Cwd, "mcpServers", []any{}),
		AuthMethodID: l.AuthMethodID,
		Stderr:       w,
		Spawn:        h.d.Spawn,
	})
	defer h.mgr.DisposeLoose(&acpsession.ModelAgent{Provider: p})
	tctx, cancel := context.WithTimeout(ctx, timeout)
	ranOut := func() bool { return errors.Is(tctx.Err(), context.DeadlineExceeded) }
	if dl != nil {
		cancel()
		tctx, cancel, ranOut = dl.Wait(ctx, timeout, l.Progress)
	}
	defer cancel()
	resp, err := p.InitSession(tctx, nil)
	if err != nil {
		return nil, tail.String(), ranOut() && ctx.Err() == nil, err
	}
	if resp == nil {
		resp = jsjson.NewObject()
	} else {
		resp = probeDiscoveredModelCaps(tctx, p.Model(), resp)
	}
	b, err := jsjson.Marshal(resp)
	if err != nil {
		return nil, "", false, err
	}
	return b, "", false, nil
}

const (
	maxDiscoverModelProbes    = 32
	discoverModelProbeTimeout = 5 * time.Second
)

// probeDiscoveredModelCaps switches across the "model" config option's choices
// on the throwaway discovery session so every model's thinking-depth and Fast
// capabilities are known immediately on Fetch Models — not only the session's
// default model (e.g. agy acp's per-model thought_level; Discord: tangcuyu).
func probeDiscoveredModelCaps(ctx context.Context, m *acp.Model, resp *jsjson.Object) *jsjson.Object {
	if m == nil || resp == nil {
		return resp
	}
	raw, err := jsjson.Marshal(resp)
	if err != nil {
		return resp
	}
	var typed acpsession.SessionResponse
	if json.Unmarshal(raw, &typed) != nil {
		return resp
	}
	modelOpt := acpsession.FindModelConfigOption(&typed)
	if modelOpt == nil {
		return resp
	}
	configID, _ := modelOpt.ID.(string)
	if configID == "" {
		return resp
	}
	values := acpsession.OptionValues(modelOpt)
	if len(values) <= 1 {
		return resp
	}
	sid := typed.SessionID
	if sid == "" {
		sid = m.SessionID()
	}
	conn := m.Connection()
	if sid == "" || conn == nil {
		return resp
	}

	perModel := jsjson.NewObject()
	record := func(modelID string, r *acpsession.SessionResponse) {
		if modelID == "" || r == nil {
			return
		}
		entry := jsjson.NewObject()
		if efforts := acpsession.EffortValues(r); len(efforts) > 0 {
			arr := make([]any, len(efforts))
			for i, e := range efforts {
				arr[i] = e
			}
			entry.Set("effortValues", arr)
		}
		if acpsession.SupportsFast(r) {
			entry.Set("fast", true)
		}
		if acpsession.SupportsUltrafast(r) {
			entry.Set("ultrafast", true)
		}
		perModel.Set(modelID, entry)
	}

	cur, _ := modelOpt.CurrentValue.(string)
	if cur != "" {
		record(cur, &typed)
	}

	pctx, cancel := context.WithTimeout(ctx, discoverModelProbeTimeout)
	defer cancel()
	seen := map[string]bool{cur: true}
	probed := 0
	for _, val := range values {
		if val == "" || seen[val] {
			continue
		}
		seen[val] = true
		if probed >= maxDiscoverModelProbes || pctx.Err() != nil {
			break
		}
		probed++
		res, err := conn.SetSessionConfigOption(pctx, jsjson.Obj("sessionId", sid, "configId", configID, "value", val))
		if err != nil {
			var re *acp.RequestError
			if pctx.Err() != nil || (errors.As(err, &re) && re.Code == -32601) {
				break
			}
			continue
		}
		optsRaw, ok := res.Get("configOptions")
		if !ok {
			continue
		}
		b, err := jsjson.Marshal(optsRaw)
		if err != nil {
			continue
		}
		var next acpsession.SessionResponse
		if json.Unmarshal(b, &next.ConfigOptions) == nil && len(next.ConfigOptions) > 0 {
			record(val, &next)
		}
	}
	if perModel.Len() == 0 {
		return resp
	}
	out := resp.Clone()
	out.Set("_almaModelCaps", perModel)
	return out
}

// hiddenStart is acpStartupFailureText's test for an error that hides why
// the agent would not start.
var hiddenStart = lazyre.New(`Timeout:|did not respond|Unknown error`)

// discoverFailure is the discovery's last error as Node's catch sees it: a
// spawn failure as it is; an agent that exited, timed out or failed without
// saying why, what it wrote to stderr when it wrote anything.
func discoverFailure(acpCommand string, err error, stderr string, timedOut bool) error {
	var spawn *acp.SpawnError
	if errors.As(err, &spawn) {
		e := *spawn
		e.Command = acpCommand
		return &AgentSaidError{e.Error()}
	}
	var exited *acp.ExitedError
	var re *acp.RequestError
	msg := err.Error()
	switch {
	case errors.As(err, &exited):
		e := *exited
		e.Command = acpCommand
		msg = e.Error()
		if exited.Stderr != "" {
			stderr = exited.Stderr
		}
	case timedOut:
		msg = `Timeout: "` + acpCommand + `" did not respond. Make sure it is installed and working.`
	case errors.As(err, &re):
		msg = re.Detail()
	}
	if exited != nil || hiddenStart.MatchString(msg) {
		if said := acpsession.StartupErrorText(stderr); said != "" {
			return &AgentSaidError{`"` + acpCommand + `" failed to start: ` + said}
		}
	}
	return errors.New(msg)
}

// stderrBuf keeps the last 64 KB the agent wrote to stderr.
type stderrBuf struct {
	mu  sync.Mutex
	buf []byte
}

func (b *stderrBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if n := len(b.buf); n > 64<<10 {
		b.buf = append([]byte(nil), b.buf[n-64<<10:]...)
	}
	return len(p), nil
}

func (b *stderrBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}
