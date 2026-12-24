package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
	"github.com/aaronburt/j3/internal/web"
)

const (
	attachmentOnlyPrompt = "Review only the file(s) attached to this message. Do not inspect or modify other workspace files unless I ask."
	keepMessages         = 6
	compactThreshold     = 0.75
	fallbackContextToks  = 128000
	autoTitleRunes       = 60
	// maxSteerRestarts caps how many times steering may restart a step
	// without counting it against maxSteps. Past the cap, restarts use up
	// steps, so a stream of steers cannot keep a capped turn running forever.
	maxSteerRestarts = 20
	// maxRestored caps how many messages restoreRequest puts back.
	maxRestored         = 10
	defaultSessionTitle = "New session"
	systemPrompt        = "You are Jammy, an autonomous assistant working inside a sandboxed Linux workspace. " +
		"Use tools only when needed to fulfil the user's request, and verify any work you perform before answering. " +
		"Be concise and answer directly. Do not mention tools, tool calls, memory notes, or internal context unless the user explicitly asks about them."
)

type LLM interface {
	StreamTurn(ctx context.Context, provider, model string, msgs []schemas.ChatMessage, tools []schemas.ChatTool, onDelta func(string)) (llm.Turn, error)
}

type reasoningLLM interface {
	StreamTurnWithReasoning(ctx context.Context, provider, model, reasoning string, msgs []schemas.ChatMessage, tools []schemas.ChatTool, onDelta func(string)) (llm.Turn, error)
}

type contextLimitLLM interface {
	ModelContextLimit(ctx context.Context, provider, model string) (int, error)
}

type tokenCounterLLM interface {
	CountTokens(ctx context.Context, provider, model string, msgs []schemas.ChatMessage) (int, error)
}

func (a *Agent) countTokens(ctx context.Context, sess store.Session, msgs []schemas.ChatMessage) int {
	if tc, ok := a.LLM.(tokenCounterLLM); ok {
		if n, err := tc.CountTokens(ctx, sess.Provider, sess.Model, msgs); err == nil && n > 0 {
			return n
		}
	}
	return estimateTokens(msgs)
}

func streamTurn(ctx context.Context, l LLM, provider, model, reasoning string, msgs []schemas.ChatMessage, tools []schemas.ChatTool, onDelta func(string)) (llm.Turn, error) {
	if reasoning != "" {
		if rl, ok := l.(reasoningLLM); ok {
			return rl.StreamTurnWithReasoning(ctx, provider, model, reasoning, msgs, tools, onDelta)
		}
	}
	return l.StreamTurn(ctx, provider, model, msgs, tools, onDelta)
}

func (a *Agent) reasoningEffort() string {
	if a.Config == nil {
		return ""
	}
	if rc := a.Config.Load(); rc != nil {
		if v := strings.TrimSpace(rc.ReasoningEffort); v != "" && v != "auto" {
			return v
		}
	}
	return ""
}

type topReasoningLLM interface {
	TopReasoningEffort(ctx context.Context, provider, model string) string
}

// turnReasoning is the effort for a turn in sess. A saved goal's chat has a
// setting of its own, which is the most the model offers until the user
// chooses otherwise.
func (a *Agent) turnReasoning(ctx context.Context, sess store.Session) string {
	if a.Config == nil || a.Store == nil || !a.hasGoal(ctx, sess.ID) {
		return a.reasoningEffort()
	}
	switch v := a.Config.Load().GoalReasoningEffort(); v {
	case config.GoalReasoningHighest:
		if l, ok := a.LLM.(topReasoningLLM); ok {
			if effort := l.TopReasoningEffort(ctx, sess.Provider, sess.Model); effort != "" {
				return effort
			}
		}
		return a.reasoningEffort()
	case "auto":
		return a.reasoningEffort()
	default:
		return v
	}
}

func (a *Agent) wakeGoal(id string) {
	if a.WakeGoal != nil {
		a.WakeGoal(id)
	}
}

func reasoningLabel(effort string) string {
	if effort != "" {
		return effort
	}
	return "auto (provider default)"
}

func modelLabel(provider, model string) string {
	provider = strings.TrimSpace(provider)
	model = strings.TrimSpace(model)
	switch {
	case provider != "" && model != "":
		return provider + "/" + model
	case model != "":
		return model
	case provider != "":
		return provider
	default:
		return "unknown"
	}
}

type Event struct {
	Type       string  `json:"type"`
	SessionID  string  `json:"session_id,omitempty"`
	Text       string  `json:"text,omitempty"`
	Reason     string  `json:"reason,omitempty"`
	ToolCallID string  `json:"tool_call_id,omitempty"`
	Name       string  `json:"name,omitempty"`
	Arguments  string  `json:"arguments,omitempty"`
	TokensIn   int     `json:"tokens_in,omitempty"`
	TokensOut  int     `json:"tokens_out,omitempty"`
	CostUSD    float64 `json:"cost_usd,omitempty"`
	// Card is the card that a show_card call put in the chat.
	Card *CardView `json:"card,omitempty"`
	// CardAnswer is set on a user_message that answers a card.
	CardAnswer *CardAnswer `json:"card_answer,omitempty"`
}

type SteerInput struct {
	Prompt      string
	Attachments []Attachment
	// Card is set when Prompt stands for an answer to a card.
	Card *CardAnswer
	// automatic is set when the user did not send this themselves.
	automatic bool
}

var ErrTurnAlreadyRunning = errors.New("a turn is already running for this session")

type steerRun struct {
	mu     sync.Mutex
	items  []SteerInput
	cancel context.CancelFunc
}

func (r *steerRun) push(in SteerInput) {
	r.mu.Lock()
	r.items = append(r.items, in)
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (r *steerRun) setCancel(cancel context.CancelFunc) {
	r.mu.Lock()
	r.cancel = cancel
	r.mu.Unlock()
}

func (r *steerRun) clearCancel() {
	r.mu.Lock()
	r.cancel = nil
	r.mu.Unlock()
}

func (r *steerRun) drain() []SteerInput {
	r.mu.Lock()
	items := r.items
	r.items = nil
	r.mu.Unlock()
	return items
}

func (r *steerRun) hasPending() bool {
	r.mu.Lock()
	pending := len(r.items) > 0
	r.mu.Unlock()
	return pending
}

type Agent struct {
	// picks remembers the skills chosen for a request, so a turn asks once.
	picks pickCache

	Store     *store.Store
	LLM       LLM
	Workspace Workspace
	Config    *config.Holder
	Brain     *Brain
	Approvals *Approvals
	Search    *web.Searcher
	Fetch     fetcher
	Browser   pageBrowser
	SSH       SSHGateway
	// HTTPClient overrides the SSRF-safe client used by http_request (tests).
	HTTPClient *http.Client
	// Scheduler runs scheduled jobs; nil hides the schedule_* tools.
	Scheduler Scheduler
	// WakeGoal, when set, starts work on a goal that has something to do now.
	WakeGoal      func(id string)
	ContextTokens int
	sourceMu      sync.Mutex
	sourced       map[string]map[string]struct{}
	steerMu       sync.Mutex
	steers        map[string]*steerRun
}

func (a *Agent) beginRun(sessionID string) (*steerRun, error) {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	if a.steers == nil {
		a.steers = map[string]*steerRun{}
	}
	if _, exists := a.steers[sessionID]; exists {
		return nil, ErrTurnAlreadyRunning
	}
	run := &steerRun{}
	a.steers[sessionID] = run
	return run, nil
}

func (a *Agent) detachRun(sessionID string, run *steerRun) []SteerInput {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	if a.steers[sessionID] == run {
		delete(a.steers, sessionID)
	}
	return run.drain()
}

func (a *Agent) finishRun(sessionID string, run *steerRun) bool {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	if a.steers[sessionID] != run {
		return true
	}
	if run.hasPending() {
		return false
	}
	delete(a.steers, sessionID)
	return true
}

func (a *Agent) Steer(sessionID string, input SteerInput) bool {
	a.steerMu.Lock()
	run := a.steers[sessionID]
	if run == nil {
		a.steerMu.Unlock()
		return false
	}
	run.push(input)
	a.steerMu.Unlock()
	return true
}

func (a *Agent) contextLimitFor(ctx context.Context, provider, model string) int {
	if a.ContextTokens > 0 {
		return a.ContextTokens
	}
	if cl, ok := a.LLM.(contextLimitLLM); ok {
		if limit, err := cl.ModelContextLimit(ctx, provider, model); err == nil && limit > 0 {
			return limit
		}
	}
	return fallbackContextToks
}

func (a *Agent) compactLimitFor(limit int) int {
	if limit <= 0 {
		limit = fallbackContextToks
	}
	configured := 0
	if a.Config != nil {
		if rc := a.Config.Load(); rc != nil {
			configured = rc.CompactLimit
		}
	}
	if configured > 0 {
		if configured < limit {
			return configured
		}
		return limit
	}
	return int(float64(limit) * compactThreshold)
}

func (a *Agent) ContextInfo(ctx context.Context, provider, model string) (int, int) {
	limit := a.contextLimitFor(ctx, provider, model)
	return limit, a.compactLimitFor(limit)
}

func textMessage(role schemas.ChatMessageRole, text string) schemas.ChatMessage {
	return schemas.ChatMessage{Role: role, Content: &schemas.ChatMessageContent{ContentStr: &text}}
}

func messageText(m schemas.ChatMessage) string {
	if m.Content != nil && m.Content.ContentStr != nil {
		return *m.Content.ContentStr
	}
	return ""
}

func autoTitle(prompt string) string {
	joined := strings.Join(strings.Fields(prompt), " ")
	r := []rune(joined)
	if len(r) > autoTitleRunes {
		joined = string(r[:autoTitleRunes])
	}
	return joined
}

func (a *Agent) persist(ctx context.Context, sessionID string, m schemas.ChatMessage, turn llm.Turn) error {
	return a.persistWith(ctx, sessionID, m, turn, messageExtras{})
}

// messagePayload is m as it is stored, with this app's own fields added. They
// are dropped again when the message is loaded for the model.
func messagePayload(m schemas.ChatMessage, x messageExtras) ([]byte, error) {
	payload, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	extra, err := json.Marshal(x)
	if err != nil || string(extra) == "{}" {
		return payload, err
	}
	merged := map[string]json.RawMessage{}
	for _, part := range [][]byte{payload, extra} {
		if err := json.Unmarshal(part, &merged); err != nil {
			return nil, err
		}
	}
	return json.Marshal(merged)
}

func (a *Agent) persistWith(ctx context.Context, sessionID string, m schemas.ChatMessage, turn llm.Turn, x messageExtras) error {
	payload, err := messagePayload(m, x)
	if err != nil {
		return err
	}
	rec := store.Message{
		SessionID:   sessionID,
		Role:        string(m.Role),
		Text:        messageText(m),
		PayloadJSON: string(payload),
		TokensIn:    turn.TokensIn,
		TokensOut:   turn.TokensOut,
		CostUSD:     turn.CostUSD,
	}
	if m.ChatToolMessage != nil && m.ToolCallID != nil {
		rec.ToolCallID = *m.ToolCallID
	}
	_, err = a.Store.AddMessage(ctx, rec)
	return err
}

type loaded struct {
	ids  []int64
	msgs []schemas.ChatMessage
}

func (a *Agent) load(ctx context.Context, sess store.Session) (loaded, error) {
	rows, err := a.Store.Messages(ctx, sess.ID, sess.CompactedBeforeID)
	if err != nil {
		return loaded{}, err
	}
	var l loaded
	for _, r := range rows {
		var m schemas.ChatMessage
		if err := json.Unmarshal([]byte(r.PayloadJSON), &m); err != nil {
			return loaded{}, fmt.Errorf("message %d: %w", r.ID, err)
		}
		stampMessage(&m, r.CreatedAt)
		l.ids = append(l.ids, r.ID)
		l.msgs = append(l.msgs, m)
	}
	if sess.CompactedBeforeID > 0 && len(l.msgs) > 0 && l.msgs[0].Role != schemas.ChatMessageRoleUser {
		if err := a.restoreRequest(ctx, sess, &l); err != nil {
			return loaded{}, err
		}
	}
	return l, nil
}

// restoreRequest puts the latest compacted user message back at the start of
// the history. Compaction may cut inside a long turn, and both the model and
// the approval classifier still need the request that turn is working on.
func (a *Agent) restoreRequest(ctx context.Context, sess store.Session, l *loaded) error {
	// A tap on a card says little without what the user asked before it.
	for before, n := sess.CompactedBeforeID, 0; n < maxRestored; n++ {
		r, err := a.Store.LastUserMessage(ctx, sess.ID, before)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		var m schemas.ChatMessage
		if err := json.Unmarshal([]byte(r.PayloadJSON), &m); err != nil {
			return fmt.Errorf("message %d: %w", r.ID, err)
		}
		tapped := isTappedAnswer(messageText(m))
		stampMessage(&m, r.CreatedAt)
		l.ids = append([]int64{r.ID}, l.ids...)
		l.msgs = append([]schemas.ChatMessage{m}, l.msgs...)
		if !tapped {
			return nil
		}
		before = r.ID - 1
	}
	return nil
}

// stampMessage prefixes the text of a user or assistant message with the time it
// was stored, so the model can see when each turn happened. It only touches the
// copy sent to the model, never the stored message, and it leaves messages with
// no plain text (tool calls, structured content) alone.
func stampMessage(m *schemas.ChatMessage, at time.Time) {
	if at.IsZero() || (m.Role != schemas.ChatMessageRoleUser && m.Role != schemas.ChatMessageRoleAssistant) {
		return
	}
	if m.Content == nil || m.Content.ContentStr == nil || *m.Content.ContentStr == "" {
		return
	}
	stamped := "[" + at.UTC().Format(time.RFC3339) + "] " + *m.Content.ContentStr
	m.Content = &schemas.ChatMessageContent{ContentStr: &stamped}
}

func (a *Agent) request(ctx context.Context, sess store.Session, history []schemas.ChatMessage) []schemas.ChatMessage {
	return append([]schemas.ChatMessage{textMessage(schemas.ChatMessageRoleSystem, a.system(ctx, sess, a.pickSkills(ctx, sess, history)...))}, history...)
}

func estimateTokens(msgs []schemas.ChatMessage) int {
	n := 0
	for _, m := range msgs {
		b, _ := json.Marshal(m)
		n += len(b)
	}
	return n / 4
}

func (a *Agent) persistUserInput(ctx context.Context, sessionID string, in SteerInput, emit func(Event)) error {
	userText := in.Prompt
	if len(in.Attachments) > 0 {
		prefix := a.preprocessAttachments(ctx, sessionID, in.Attachments, emit)
		if strings.TrimSpace(userText) == "" {
			userText = attachmentOnlyPrompt
		}
		userText = prefix + "\n" + userText
	}
	extras := messageExtras{Attachments: in.Attachments, CardAnswer: in.Card, Automatic: in.automatic}
	if err := a.persistWith(ctx, sessionID, textMessage(schemas.ChatMessageRoleUser, userText), llm.Turn{}, extras); err != nil {
		return err
	}
	emit(Event{Type: "user_message", SessionID: sessionID, Text: in.Prompt, CardAnswer: in.Card})
	return nil
}

func (a *Agent) applySteer(ctx context.Context, sessionID string, run *steerRun, emit func(Event)) error {
	for _, in := range run.drain() {
		if err := a.persistUserInput(ctx, sessionID, in, emit); err != nil {
			return err
		}
		emit(Event{Type: "steer_applied", SessionID: sessionID})
	}
	return nil
}

type runOptions struct {
	sessionID   string
	prompt      string
	attachments []Attachment
	maxSteps    int
	headless    bool
	subagent    bool
	goal        bool
	card        *CardAnswer
}

func (a *Agent) Run(ctx context.Context, sessionID, prompt string, emit func(Event)) error {
	return a.run(ctx, runOptions{sessionID: sessionID, prompt: prompt}, emit)
}

func (a *Agent) RunWithAttachments(ctx context.Context, sessionID, prompt string, attachments []Attachment, emit func(Event)) error {
	return a.run(ctx, runOptions{sessionID: sessionID, prompt: prompt, attachments: attachments}, emit)
}

func (a *Agent) RunHeadless(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(Event)) error {
	return a.run(ctx, runOptions{sessionID: sessionID, prompt: prompt, maxSteps: maxSteps, headless: true}, emit)
}

// NothingToReport is what a scheduled run replies with when the user does not
// need to hear from it.
const NothingToReport = "NOTHING_TO_REPORT"

// IsNothingToReport allows for the punctuation models put around it.
func IsNothingToReport(reply string) bool {
	return strings.Trim(reply, " \n.*`\"'") == NothingToReport
}

const scheduledNote = "\n\n(This is a scheduled run. Your final reply is sent to the user as a report. If there is nothing new or worth telling them, reply with exactly " + NothingToReport + ".)"

// approvalTTL bounds how long an unattended run waits in the approval inbox.
const approvalTTL = 24 * time.Hour

type unattendedKey struct{}

type previousReportKey struct{}

// WithPreviousReport makes a scheduled run's last report available through the
// previous_report tool. It is deliberately not put in the prompt: it may
// contain web text, which must not gain the authority of a user request.
func WithPreviousReport(ctx context.Context, report string) context.Context {
	return context.WithValue(ctx, previousReportKey{}, report)
}

func previousReportFrom(ctx context.Context) string {
	report, _ := ctx.Value(previousReportKey{}).(string)
	return report
}

// RunUnattended runs a scheduled job. Unlike RunHeadless, a call that needs
// approval pauses the run until the user answers it from the inbox.
func (a *Agent) RunUnattended(ctx context.Context, sessionID, prompt string, maxSteps int, emit func(Event)) error {
	handle, err := a.BeginTurn(sessionID)
	if err != nil {
		return err
	}
	return a.RunUnattendedTurn(ctx, handle, prompt, maxSteps, emit)
}

// RunUnattendedTurn is RunUnattended for a turn the caller has already begun.
func (a *Agent) RunUnattendedTurn(ctx context.Context, handle *TurnHandle, prompt string, maxSteps int, emit func(Event)) error {
	if handle == nil || handle.owner != a || handle.run == nil {
		return errors.New("invalid turn handle")
	}
	ctx = context.WithValue(ctx, unattendedKey{}, true)
	return a.execute(ctx, runOptions{sessionID: handle.sessionID, prompt: prompt + scheduledNote, maxSteps: maxSteps}, handle.run, emit)
}

// PostReport adds a scheduled job's report to the chat it was scheduled from.
// It returns ErrTurnAlreadyRunning while that chat is busy.
func (a *Agent) PostReport(ctx context.Context, sessionID, jobName, report string, emit func(Event)) error {
	if _, err := a.Store.GetSession(ctx, sessionID); err != nil {
		return err
	}
	run, err := a.beginRun(sessionID)
	if err != nil {
		return err
	}
	defer func() {
		for _, in := range a.detachRun(sessionID, run) {
			if err := a.persistUserInput(context.WithoutCancel(ctx), sessionID, in, emit); err != nil {
				log.Printf("scheduled report: keep message: %v", err)
			}
		}
		emit(Event{Type: "turn_done", SessionID: sessionID})
	}()
	marker := fmt.Sprintf("Scheduled job %q ran.", jobName)
	if err := a.persistWith(ctx, sessionID, textMessage(schemas.ChatMessageRoleUser, marker), llm.Turn{}, messageExtras{Automatic: true}); err != nil {
		return err
	}
	return a.persist(ctx, sessionID, textMessage(schemas.ChatMessageRoleAssistant, report), llm.Turn{})
}

// listedSite is the refusal for a page tool aimed at a site on the bot block
// list, or "".
func (a *Agent) listedSite(ctx context.Context, tc llm.ToolCall) string {
	if a.Store == nil || tc.Name != "web_fetch" && tc.Name != "web_screenshot" && tc.Name != "browser_open" {
		return ""
	}
	raw, ok := fetchURLArg(tc.Arguments)
	if !ok {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if listed, err := a.Store.IsBotBlocked(ctx, u.Hostname()); err != nil || !listed {
		return "" // the tool checks again, and reports a list it cannot read
	}
	return web.ListedError(u.Hostname()).Error()
}

func (a *Agent) webFetchPolicy(sessionID string, tc llm.ToolCall) string {
	rc := a.Config.Load()
	if explicit, ok := rc.ExplicitPolicy(tc.Name); ok && explicit != "auto" {
		return explicit
	}
	u, ok := fetchURLArg(tc.Arguments)
	if ok && a.isSourced(sessionID, u) {
		return "auto"
	}
	return "ask"
}

func (a *Agent) askApproval(ctx context.Context, sessionID string, tc llm.ToolCall, reason, suggestion string, emit func(Event)) (string, bool, error) {
	return a.askApprovalPreview(ctx, sessionID, tc, a.preview(ctx, tc), reason, suggestion, emit)
}

// askApprovalPreview asks the user, showing preview as what the call will do.
func (a *Agent) askApprovalPreview(ctx context.Context, sessionID string, tc llm.ToolCall, preview, reason, suggestion string, emit func(Event)) (string, bool, error) {
	if a.Approvals == nil {
		return "Denied: approval is not available", false, nil
	}
	approvalID := a.Approvals.Register(tc.ID)
	emit(Event{Type: "approval_required", SessionID: sessionID, ToolCallID: approvalID, Name: tc.Name, Arguments: tc.Arguments, Text: preview, Reason: reason})
	waitCtx := ctx
	unattended, _ := ctx.Value(unattendedKey{}).(bool)
	if unattended {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithTimeout(ctx, approvalTTL)
		defer cancel()
	}
	approved, err := a.Approvals.Wait(waitCtx, approvalID)
	emit(Event{Type: "approval_resolved", SessionID: sessionID, ToolCallID: approvalID, Text: resolution(approved, err)})
	if err != nil {
		if unattended && ctx.Err() == nil {
			return "Denied: the approval request expired", false, nil
		}
		return "", false, err
	}
	if !approved {
		return withSuggestion("Denied by user", suggestion), false, nil
	}
	return "", true, nil
}

func resolution(approved bool, err error) string {
	if err == nil && approved {
		return "approved"
	}
	return "denied"
}

func (a *Agent) checkApproval(ctx context.Context, headless bool, sess store.Session, history []schemas.ChatMessage, tc llm.ToolCall, emit func(Event)) (string, bool, error) {
	if tc.Name == "browser_click" || tc.Name == "browser_fill" {
		return a.browserApproval(ctx, headless, sess, history, tc, emit)
	}
	if tc.Name == "apt_install" {
		return a.aptApproval(ctx, headless, sess.ID, tc, emit)
	}
	if tc.Name == "browser_open" && localURL(tc.Arguments) {
		return "Denied: the browser only opens public addresses", false, nil
	}
	if reason := a.secretGate(tc); reason != "" {
		if a.Config.Load().Policy(tc.Name) == "deny" {
			return "Denied by policy", false, nil
		}
		if headless {
			return "Denied: this call " + reason + " and approval is not available in headless runs", false, nil
		}
		return a.askApproval(ctx, sess.ID, tc, "Secret safety: this call "+reason+".", "Use http_request with {{secret:NAME}} in an Authorization header, and do not echo or store secrets.", emit)
	}
	policy := a.Config.Load().Policy(tc.Name)
	// Do not ask the user to approve a visit that will not happen.
	if refusal := a.listedSite(ctx, tc); refusal != "" && policy != "deny" {
		return refusal, false, nil
	}
	if tc.Name == "web_fetch" || tc.Name == "web_screenshot" || tc.Name == "browser_open" {
		policy = a.webFetchPolicy(sess.ID, tc)
	}
	if tc.Name == "ssh_exec" {
		var denied string
		if policy, denied = a.sshExecPolicy(ctx, tc); policy == "deny" {
			return denied, false, nil
		}
	}
	switch policy {
	case "auto":
		return "", true, nil
	case "deny":
		return "Denied by policy", false, nil
	case "ask":
		if headless {
			return "Denied: approval is not available in headless runs", false, nil
		}
		return a.askApproval(ctx, sess.ID, tc, "", "", emit)
	case "smart":
		decision, reason, suggestion, err := a.classifyTool(ctx, sess, history, tc)
		if err != nil {
			return "", false, err
		}
		switch decision {
		case "approve":
			return "", true, nil
		case "deny":
			if reason == "" {
				reason = "unsafe or unrelated to the user request"
			}
			return withSuggestion("Denied by classifier: "+reason, suggestion), false, nil
		default:
			if headless {
				return withSuggestion("Denied: approval is not available in headless runs", suggestion), false, nil
			}
			return a.askApproval(ctx, sess.ID, tc, reason, suggestion, emit)
		}
	default:
		return "Denied by policy", false, nil
	}
}

func (a *Agent) persistToolMessage(ctx context.Context, sessionID, toolCallID, result string, x messageExtras) error {
	msg := textMessage(schemas.ChatMessageRoleTool, result)
	id := toolCallID
	msg.ChatToolMessage = &schemas.ChatToolMessage{ToolCallID: &id}
	return a.persistWith(context.WithoutCancel(ctx), sessionID, msg, llm.Turn{}, x)
}

func (a *Agent) abortToolCalls(ctx context.Context, sessionID string, calls []llm.ToolCall, cause error) error {
	var repairErr error
	for _, tc := range calls {
		if err := a.persistToolMessage(ctx, sessionID, tc.ID, "Cancelled", messageExtras{}); err != nil && repairErr == nil {
			repairErr = err
		}
	}
	if repairErr != nil {
		return errors.Join(cause, repairErr)
	}
	return cause
}

func (a *Agent) run(ctx context.Context, opts runOptions, emit func(Event)) error {
	run, err := a.beginRun(opts.sessionID)
	if err != nil {
		return err
	}
	return a.execute(ctx, opts, run, emit)
}

type TurnHandle struct {
	owner     *Agent
	run       *steerRun
	sessionID string
}

func (a *Agent) BeginTurn(sessionID string) (*TurnHandle, error) {
	run, err := a.beginRun(sessionID)
	if err != nil {
		return nil, err
	}
	return &TurnHandle{owner: a, run: run, sessionID: sessionID}, nil
}

// Release frees a turn that was begun but will not run.
func (h *TurnHandle) Release() {
	h.owner.detachRun(h.sessionID, h.run)
}

func (a *Agent) RunTurn(ctx context.Context, handle *TurnHandle, prompt string, attachments []Attachment, emit func(Event)) error {
	if handle == nil || handle.owner != a || handle.run == nil {
		return errors.New("invalid turn handle")
	}
	return a.execute(ctx, runOptions{sessionID: handle.sessionID, prompt: prompt, attachments: attachments}, handle.run, emit)
}

// RunGoal runs a /goal turn: the agent keeps working until the job is done or
// the configured step cap is hit, at which point the classifier may extend it.
func (a *Agent) RunGoal(ctx context.Context, handle *TurnHandle, prompt string, attachments []Attachment, emit func(Event)) error {
	if handle == nil || handle.owner != a || handle.run == nil {
		return errors.New("invalid turn handle")
	}
	return a.execute(ctx, runOptions{sessionID: handle.sessionID, prompt: goalPrompt(prompt), attachments: attachments, goal: true}, handle.run, emit)
}

// hasGoal reports whether the session is the chat of an active saved goal.
func (a *Agent) hasGoal(ctx context.Context, sessionID string) bool {
	g, err := a.Store.GoalBySession(ctx, sessionID)
	return err == nil && g.Status == store.GoalActive
}

func (a *Agent) execute(ctx context.Context, opts runOptions, run *steerRun, emit func(Event)) error {
	sessionID := opts.sessionID
	defer func() {
		remaining := a.detachRun(sessionID, run)
		if len(remaining) == 0 {
			return
		}
		flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		for _, in := range remaining {
			if err := a.persistUserInput(flushCtx, sessionID, in, emit); err == nil {
				emit(Event{Type: "steer_applied", SessionID: sessionID})
			}
		}
	}()
	sess, err := a.Store.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}
	// Zero means no cap: a chat turn or goal check-in runs until the model is
	// finished or the user stops it. Scheduled jobs and subagents pass one.
	maxSteps := opts.maxSteps
	extensions, maxExtensions, extendBy := 0, 0, 0
	if opts.goal {
		maxSteps, extendBy, maxExtensions = a.Config.Load().GoalLimits()
	}
	unattended, _ := ctx.Value(unattendedKey{}).(bool)
	first := SteerInput{Prompt: opts.prompt, Attachments: opts.attachments, Card: opts.card, automatic: unattended || opts.headless || opts.subagent}
	if err := a.persistUserInput(ctx, sessionID, first, emit); err != nil {
		return err
	}
	if sess.Title == defaultSessionTitle {
		msgs, err := a.Store.Messages(ctx, sessionID, 0)
		if err != nil {
			return err
		}
		if len(msgs) == 1 {
			titleSource := strings.TrimSpace(opts.prompt)
			if (titleSource == "" || titleSource == attachmentOnlyPrompt) && len(opts.attachments) > 0 {
				titleSource = opts.attachments[0].Name
			}
			if title := autoTitle(titleSource); title != "" {
				if err := a.Store.RenameSession(ctx, sessionID, title); err != nil {
					return err
				}
				emit(Event{Type: "session_updated", SessionID: sessionID, Text: title})
			}
		}
	}
	tools := a.toolDefs(ctx)
	if previousReportFrom(ctx) != "" && !opts.subagent {
		tools = append(tools, toolTable["previous_report"].def)
	}
	if opts.subagent {
		tools = slices.DeleteFunc(tools, func(t schemas.ChatTool) bool { return t.Function != nil && t.Function.Name == "subagent_run" })
	}
	if opts.headless || opts.subagent || (unattended && !a.hasGoal(ctx, sessionID)) {
		// Nobody is there to read a card: these runs end in a report.
		tools = slices.DeleteFunc(tools, func(t schemas.ChatTool) bool { return t.Function != nil && t.Function.Name == "show_card" })
	}
	compactLimit := a.compactLimitFor(a.contextLimitFor(ctx, sess.Provider, sess.Model))

	// Whether this chat tracks a goal is looked up when it matters: a goal can be
	// deleted while its chat goes on.
	goal := &goalTurn{unattended: unattended}
	goal.newInput(ctx, a, sessionID)

	steerRestarts := 0
	for step := 0; ; step++ {
		if maxSteps > 0 && step >= maxSteps {
			if !opts.goal || extensions >= maxExtensions {
				break
			}
			hist, err := a.load(ctx, sess)
			if err != nil {
				return err
			}
			ok, reason, err := a.goalExtend(ctx, sess, hist.msgs)
			if err != nil {
				return err
			}
			if !ok {
				emit(Event{Type: "error", SessionID: sessionID, Text: fmt.Sprintf("goal stopped after %d steps: %s", step, reason)})
				emit(Event{Type: "turn_done", SessionID: sessionID})
				return nil
			}
			extensions++
			maxSteps += extendBy
			emit(Event{Type: "goal_extended", SessionID: sessionID, Text: fmt.Sprintf("Goal extended by %d steps (%d/%d): %s", extendBy, extensions, maxExtensions, reason)})
		}
		if run.hasPending() {
			if err := a.applySteer(ctx, sessionID, run, emit); err != nil {
				return err
			}
			goal.newInput(ctx, a, sessionID)
		}
		hist, err := a.load(ctx, sess)
		if err != nil {
			return err
		}
		if a.countTokens(ctx, sess, hist.msgs) > compactLimit {
			if sess, err = a.compact(ctx, sess, hist, compactLimit); err != nil {
				return fmt.Errorf("compaction: %w", err)
			}
			if hist, err = a.load(ctx, sess); err != nil {
				return err
			}
		}

		stepCtx, cancelStep := context.WithCancel(ctx)
		run.setCancel(cancelStep)
		if run.hasPending() {
			cancelStep()
		}
		var streamed strings.Builder
		turn, err := streamTurn(stepCtx, a.LLM, sess.Provider, sess.Model, a.turnReasoning(ctx, sess), goal.addNotice(a.request(ctx, sess, hist.msgs)), tools, func(d string) {
			streamed.WriteString(d)
			emit(Event{Type: "token_delta", SessionID: sessionID, Text: d})
		})
		run.clearCancel()
		canceledBySteer := err != nil && ctx.Err() == nil && stepCtx.Err() != nil && run.hasPending()
		cancelStep()
		if err != nil {
			if canceledBySteer {
				if text := streamed.String(); strings.TrimSpace(text) != "" {
					partial := llm.Turn{Text: text}
					if perr := a.persist(ctx, sessionID, partial.Message(), llm.Turn{}); perr != nil {
						return perr
					}
				}
				if steerRestarts < maxSteerRestarts {
					steerRestarts++
					step--
				}
				continue
			}
			return err
		}
		for i := range turn.ToolCalls {
			tc := &turn.ToolCalls[i]
			if tc.Name == "show_card" && tc.ID != "" {
				// An answer names its card by this id, so it must be the only one.
				used, err := a.Store.HasToolResult(ctx, sessionID, tc.ID)
				if err != nil {
					return err
				}
				if used || slices.ContainsFunc(turn.ToolCalls[:i], func(o llm.ToolCall) bool { return o.ID == tc.ID }) {
					tc.ID = ""
				}
			}
			if tc.ID == "" {
				tc.ID = fmt.Sprintf("call_%s_%d_%d_%s", sessionID, step, i, rand.Text())
			}
		}
		if err := a.persist(ctx, sessionID, turn.Message(), turn); err != nil {
			return err
		}
		emit(Event{Type: "cost_update", SessionID: sessionID, TokensIn: turn.TokensIn, TokensOut: turn.TokensOut, CostUSD: turn.CostUSD})

		if len(turn.ToolCalls) == 0 {
			if !opts.subagent && !run.hasPending() {
				again, err := a.closeGoalTurn(ctx, sess, goal, turn.Text, emit)
				if err != nil {
					return err
				}
				if again {
					continue
				}
			}
			if !a.finishRun(sessionID, run) {
				if steerRestarts < maxSteerRestarts {
					steerRestarts++
					step--
				}
				continue
			}
			emit(Event{Type: "turn_done", SessionID: sessionID})
			return nil
		}
		asked, cards := false, 0
		for i, tc := range turn.ToolCalls {
			emit(Event{Type: "tool_start", SessionID: sessionID, ToolCallID: tc.ID, Name: tc.Name, Arguments: tc.Arguments})
			approved := false
			result, execute, err := a.checkApproval(ctx, opts.headless, sess, hist.msgs, tc, func(e Event) {
				approved = approved || (e.Type == "approval_resolved" && e.Text == "approved")
				emit(e)
			})
			if err != nil {
				return a.abortToolCalls(ctx, sessionID, turn.ToolCalls[i:], err)
			}
			if execute {
				if err := ctx.Err(); err != nil {
					return a.abortToolCalls(ctx, sessionID, turn.ToolCalls[i:], err)
				}
				toolCtx := withSession(ctx, sessionID)
				toolCtx = withCostEmitter(toolCtx, func(tokensIn, tokensOut int, costUSD float64) {
					emit(Event{Type: "cost_update", SessionID: sessionID, TokensIn: tokensIn, TokensOut: tokensOut, CostUSD: costUSD})
				})
				result = a.RunTool(toolCtx, tc.Name, tc.Arguments, sess.WorkingDir)
				goal.saw(tc, result)
				goal.worked(tc, result)
			}
			if err := ctx.Err(); err != nil {
				return a.abortToolCalls(ctx, sessionID, turn.ToolCalls[i:], err)
			}
			extras := messageExtras{Approved: approved}
			card := shownCard(tc, result)
			if card != nil {
				extras.Card = &card.Card
				cards++
			}
			emit(Event{Type: "tool_output", SessionID: sessionID, ToolCallID: tc.ID, Name: tc.Name, Text: result, Card: card})
			if err := a.persistToolMessage(ctx, sessionID, tc.ID, result, extras); err != nil {
				return err
			}
			if card != nil && card.asks() {
				asked, goal.card = true, true
				if goal.state == store.StateNeedsUser {
					// The question was recorded just before its card was shown.
					if err := a.Store.SetGoalCard(ctx, sessionID, card.ID); err != nil {
						return err
					}
				}
			}
			emit(Event{Type: "tool_end", SessionID: sessionID, ToolCallID: tc.ID, Name: tc.Name})
		}
		// A card is the whole reply: a question waits for its answer, and a
		// summary needs no text after it. A goal still has its state to record.
		if (asked || cards == len(turn.ToolCalls)) && !a.hasGoal(ctx, sessionID) && a.finishRun(sessionID, run) {
			emit(Event{Type: "turn_done", SessionID: sessionID})
			return nil
		}
	}
	emit(Event{Type: "error", SessionID: sessionID, Text: fmt.Sprintf("stopped after %d steps", maxSteps)})
	emit(Event{Type: "turn_done", SessionID: sessionID})
	return nil
}

// compactionCut picks where the kept history starts: at a user message when
// that shrinks it enough. A long turn has no later one, so it is then cut
// between two of its steps, never between a tool call and its result.
func compactionCut(msgs []schemas.ChatMessage, limit int) int {
	cut := -1
	for i := len(msgs) - keepMessages; i > 0; i-- {
		if msgs[i].Role == schemas.ChatMessageRoleUser {
			cut = i
			break
		}
	}
	if cut > 0 && estimateTokens(msgs[cut:]) <= limit {
		return cut
	}
	// Index 1 is skipped: it would summarise only the request itself.
	for i := len(msgs) - keepMessages; i > 1 && i > cut; i-- {
		if msgs[i].Role == schemas.ChatMessageRoleAssistant {
			return i
		}
	}
	return cut
}

func (a *Agent) compact(ctx context.Context, sess store.Session, hist loaded, limit int) (store.Session, error) {
	cut := compactionCut(hist.msgs, limit)
	if cut <= 0 {
		return sess, nil
	}
	var b strings.Builder
	for _, m := range hist.msgs[:cut] {
		text := messageText(m)
		if m.ChatAssistantMessage != nil && len(m.ChatAssistantMessage.ToolCalls) > 0 {
			var parts []string
			if text != "" {
				parts = append(parts, text)
			}
			for _, tc := range m.ChatAssistantMessage.ToolCalls {
				name := ""
				if tc.Function.Name != nil {
					name = *tc.Function.Name
				}
				parts = append(parts, fmt.Sprintf("[tool_call %s] %s", name, tc.Function.Arguments))
			}
			text = strings.Join(parts, "\n")
		}
		fmt.Fprintf(&b, "[%s] %s\n", m.Role, Truncate(text))
	}
	ask := []schemas.ChatMessage{
		textMessage(schemas.ChatMessageRoleSystem, "Summarize the conversation so far for your own later use. Keep decisions, file paths, commands run, results and open tasks. Be dense."),
		textMessage(schemas.ChatMessageRoleUser, sess.CompactionSummary+"\n"+b.String()),
	}
	turn, err := a.LLM.StreamTurn(ctx, sess.Provider, sess.Model, ask, nil, func(string) {})
	if err != nil {
		return sess, err
	}
	if err := a.Store.SetCompaction(ctx, sess.ID, turn.Text, hist.ids[cut]-1); err != nil {
		return sess, err
	}
	return a.Store.GetSession(ctx, sess.ID)
}
