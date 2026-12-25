package chat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	CommandModel      = "model"
	CommandUsage      = "usage"
	CommandRewind     = "rewind"
	CommandInitialize = "initialize"
)

var (
	ErrCommandUnsupported = errors.New("chat command is unsupported")
	ErrCommandFailed      = errors.New("chat command failed")
	ErrCommandTimeout     = errors.New("chat command timed out")
	ErrInvalidMessage     = errors.New("invalid chat command")
)

type CommandDescriptor struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	ArgumentHint string   `json:"argument_hint"`
	Aliases      []string `json:"aliases"`
	Builtin      bool     `json:"builtin"`
}

type ModelDescriptor struct {
	Value         string `json:"value"`
	ResolvedModel string `json:"resolved_model"`
	DisplayName   string `json:"display_name"`
	Description   string `json:"description"`
}

type CommandCatalog struct {
	Commands []CommandDescriptor `json:"commands"`
	Models   []ModelDescriptor   `json:"models"`
}

type CommandResult struct {
	ClientCommandID string              `json:"client_command_id"`
	Command         string              `json:"command"`
	Status          string              `json:"status"`
	Error           *CommandResultError `json:"error,omitempty"`
	Result          any                 `json:"result,omitempty"`
}

type CommandResultError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ModelCommandResult struct {
	Model string `json:"model"`
}

type UsageCommandResult struct {
	Session             SessionUsage    `json:"session"`
	SubscriptionType    string          `json:"subscription_type,omitempty"`
	RateLimitsAvailable bool            `json:"rate_limits_available"`
	RateLimits          json.RawMessage `json:"rate_limits,omitempty"`
}

type SessionUsage struct {
	TotalCostUSD       float64               `json:"total_cost_usd"`
	TotalAPIDurationMS int64                 `json:"total_api_duration_ms"`
	TotalDurationMS    int64                 `json:"total_duration_ms"`
	TotalLinesAdded    int64                 `json:"total_lines_added"`
	TotalLinesRemoved  int64                 `json:"total_lines_removed"`
	ModelUsage         map[string]ModelUsage `json:"model_usage"`
}

type ModelUsage struct {
	InputTokens              int64   `json:"input_tokens"`
	OutputTokens             int64   `json:"output_tokens"`
	CacheReadInputTokens     int64   `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64   `json:"cache_creation_input_tokens"`
	WebSearchRequests        int64   `json:"web_search_requests"`
	CostUSD                  float64 `json:"cost_usd"`
	ContextWindow            int64   `json:"context_window"`
}

type RewindResult struct {
	UserMessageID string   `json:"user_message_id"`
	CanRewind     bool     `json:"can_rewind"`
	FilesChanged  []string `json:"files_changed"`
	Insertions    int64    `json:"insertions"`
	Deletions     int64    `json:"deletions"`
	SkippedLinks  int64    `json:"skipped_links"`
}

type pendingControlRequest struct {
	response chan controlResult
}

type controlResult struct {
	response json.RawMessage
	err      error
}

type controlResponse struct {
	Response struct {
		RequestID string          `json:"request_id"`
		Subtype   string          `json:"subtype"`
		Response  json.RawMessage `json:"response"`
		Error     string          `json:"error"`
		ErrorCode string          `json:"error_code"`
	} `json:"response"`
}

type commandExecution struct {
	fingerprint string
	result      *CommandResult
}

func (s *Session) ListCommands() (CommandCatalog, error) {
	raw, err := s.controlRequest(CommandInitialize, nil)
	if err != nil {
		return CommandCatalog{}, err
	}
	catalog, err := decodeCommandCatalog(raw)
	if err != nil {
		return CommandCatalog{}, commandError("CHAT_COMMAND_FAILED", err.Error(), ErrCommandFailed)
	}
	s.catalogMu.Lock()
	s.catalog = &catalog
	s.catalogMu.Unlock()
	return catalog, nil
}

func (s *Session) ExecuteCommand(clientCommandID, name string, arguments map[string]any) error {
	if clientCommandID == "" {
		return fmt.Errorf("%w: client_command_id is required", ErrInvalidMessage)
	}
	if name != CommandModel && name != CommandUsage && name != CommandRewind {
		return ErrCommandUnsupported
	}
	fingerprint, err := commandFingerprint(name, arguments)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidMessage, err)
	}
	s.commandsMu.Lock()
	if previous, ok := s.commands[clientCommandID]; ok {
		if previous.fingerprint != fingerprint {
			s.commandsMu.Unlock()
			return fmt.Errorf("%w: client_command_id was already used for different content", ErrInvalidMessage)
		}
		var completed *CommandResult
		if previous.result != nil {
			copy := *previous.result
			completed = &copy
		}
		s.commandsMu.Unlock()
		if completed != nil {
			s.emit(Event{EventID: newEventID(), SessionID: s.id, Type: EventCommandResult, Timestamp: time.Now().UTC(), Payload: *completed})
		}
		return nil
	}
	if err := validateCommandArguments(name, arguments); err != nil {
		s.commandsMu.Unlock()
		return err
	}
	s.stateMu.Lock()
	if s.closing {
		s.stateMu.Unlock()
		s.commandsMu.Unlock()
		return ErrClosed
	}
	if name == CommandRewind && (s.busy || s.rewinding) {
		s.stateMu.Unlock()
		s.commandsMu.Unlock()
		return ErrBusy
	}
	if name == CommandRewind {
		s.rewinding = true
	}
	s.stateMu.Unlock()
	s.commands[clientCommandID] = &commandExecution{fingerprint: fingerprint}
	s.commandsMu.Unlock()

	go s.executeCommand(clientCommandID, name, arguments)
	return nil
}

func (s *Session) executeCommand(clientCommandID, name string, arguments map[string]any) {
	if name == CommandRewind {
		defer func() {
			s.stateMu.Lock()
			s.rewinding = false
			s.stateMu.Unlock()
		}()
	}
	result, err := s.runCommand(name, arguments)
	commandResult := CommandResult{ClientCommandID: clientCommandID, Command: name, Status: "success", Result: result}
	if err != nil {
		commandResult = CommandResult{
			ClientCommandID: clientCommandID, Command: name, Status: "error",
			Error: &CommandResultError{Code: commandErrorCode(err), Message: err.Error()},
		}
	}
	s.commandsMu.Lock()
	if execution, ok := s.commands[clientCommandID]; ok {
		execution.result = &commandResult
	}
	s.commandsMu.Unlock()
	s.emit(Event{EventID: newEventID(), SessionID: s.id, Type: EventCommandResult, Timestamp: time.Now().UTC(), Payload: commandResult})
	if err == nil && name == CommandModel {
		model := result.(ModelCommandResult).Model
		s.stateMu.Lock()
		status := "idle"
		if s.busy {
			status = "generating"
		}
		s.stateMu.Unlock()
		s.emit(Event{EventID: newEventID(), SessionID: s.id, Type: EventStatusChange, Timestamp: time.Now().UTC(), Payload: StatusChange{Status: status, Model: model}})
	}
}

func (s *Session) runCommand(name string, arguments map[string]any) (any, error) {
	if name == CommandModel || name == CommandUsage {
		if err := s.requireOfficialCommand(name); err != nil {
			return nil, err
		}
	}
	switch name {
	case CommandModel:
		raw, err := s.controlRequest("set_model", map[string]any{"model": arguments["model"]})
		if err != nil {
			return nil, err
		}
		var response struct {
			Model string `json:"model"`
		}
		if err := json.Unmarshal(raw, &response); err != nil || response.Model == "" {
			return nil, commandError("CHAT_COMMAND_FAILED", "set_model response does not contain the active model", ErrCommandFailed)
		}
		return ModelCommandResult{Model: response.Model}, nil
	case CommandUsage:
		raw, err := s.controlRequest("get_usage", nil)
		if err != nil {
			return nil, err
		}
		result, err := decodeUsageResult(raw)
		if err != nil {
			return nil, commandError("CHAT_COMMAND_FAILED", err.Error(), ErrCommandFailed)
		}
		return result, nil
	case CommandRewind:
		return s.runRewind(arguments["user_message_id"].(string))
	default:
		return nil, ErrCommandUnsupported
	}
}

func (s *Session) requireOfficialCommand(name string) error {
	s.catalogMu.Lock()
	catalog := s.catalog
	s.catalogMu.Unlock()
	if catalog == nil {
		discovered, err := s.ListCommands()
		if err != nil {
			return err
		}
		catalog = &discovered
	}
	for _, command := range catalog.Commands {
		if command.Name == name {
			return nil
		}
	}
	return fmt.Errorf("%w: %s is not available in this Claude process", ErrCommandUnsupported, name)
}

func (s *Session) runRewind(userMessageID string) (RewindResult, error) {
	dryRun, err := s.controlRequest("rewind_files", map[string]any{"user_message_id": userMessageID, "dry_run": true})
	if err != nil {
		return RewindResult{}, err
	}
	result := RewindResult{UserMessageID: userMessageID, FilesChanged: []string{}}
	if err := mergeRewindResult(&result, dryRun); err != nil {
		return RewindResult{}, commandError("CHAT_COMMAND_FAILED", err.Error(), ErrCommandFailed)
	}
	if !result.CanRewind {
		return result, nil
	}
	actual, err := s.controlRequest("rewind_files", map[string]any{"user_message_id": userMessageID, "dry_run": false})
	if err != nil {
		return RewindResult{}, err
	}
	if err := mergeRewindResult(&result, actual); err != nil {
		return RewindResult{}, commandError("CHAT_COMMAND_FAILED", err.Error(), ErrCommandFailed)
	}
	return result, nil
}

func (s *Session) controlRequest(subtype string, fields map[string]any) (json.RawMessage, error) {
	s.stateMu.Lock()
	closing := s.closing
	s.stateMu.Unlock()
	if closing {
		return nil, ErrClosed
	}
	request := make(map[string]any, len(fields)+1)
	request["subtype"] = subtype
	for key, value := range fields {
		request[key] = value
	}
	requestID := uuid.NewString()
	pending := pendingControlRequest{response: make(chan controlResult, 1)}
	s.pendingMu.Lock()
	select {
	case <-s.process.done:
		s.pendingMu.Unlock()
		return nil, ErrClosed
	default:
	}
	s.pending[requestID] = pending
	s.pendingMu.Unlock()
	if err := s.writeJSON(map[string]any{"type": "control_request", "request_id": requestID, "request": request}); err != nil {
		s.removePending(requestID, pending)
		return nil, commandError("CHAT_COMMAND_FAILED", err.Error(), ErrCommandFailed)
	}
	timeout := s.controlTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case result := <-pending.response:
		return result.response, result.err
	case <-timer.C:
		s.removePending(requestID, pending)
		return nil, fmt.Errorf("%w: %s", ErrCommandTimeout, subtype)
	case <-s.process.done:
		s.removePending(requestID, pending)
		return nil, ErrClosed
	}
}

func (s *Session) handleControlResponse(data []byte) {
	var response controlResponse
	if json.Unmarshal(data, &response) != nil {
		return
	}
	s.pendingMu.Lock()
	pending, ok := s.pending[response.Response.RequestID]
	if ok {
		delete(s.pending, response.Response.RequestID)
	}
	s.pendingMu.Unlock()
	if !ok {
		return
	}
	result := controlResult{response: response.Response.Response}
	if response.Response.Subtype != "success" {
		message := response.Response.Error
		if message == "" {
			message = "Claude control request failed"
		}
		if response.Response.ErrorCode != "" {
			message += " (" + response.Response.ErrorCode + ")"
		}
		result.err = commandError("CHAT_COMMAND_FAILED", message, ErrCommandFailed)
	}
	pending.response <- result
}

func (s *Session) removePending(requestID string, pending pendingControlRequest) {
	s.pendingMu.Lock()
	if current, ok := s.pending[requestID]; ok && current.response == pending.response {
		delete(s.pending, requestID)
	}
	s.pendingMu.Unlock()
}

func (s *Session) failPending(err error) {
	s.pendingMu.Lock()
	pending := s.pending
	s.pending = make(map[string]pendingControlRequest)
	s.pendingMu.Unlock()
	for _, current := range pending {
		current.response <- controlResult{err: err}
	}
}

func commandFingerprint(name string, arguments map[string]any) (string, error) {
	encoded, err := json.Marshal(struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}{Name: name, Arguments: arguments})
	return string(encoded), err
}

func validateCommandArguments(name string, arguments map[string]any) error {
	if arguments == nil {
		return fmt.Errorf("%w: arguments must be an object", ErrInvalidMessage)
	}
	allowed := map[string]bool{}
	switch name {
	case CommandModel:
		allowed["model"] = true
	case CommandRewind:
		allowed["user_message_id"] = true
		allowed["confirmed"] = true
	}
	for key := range arguments {
		if !allowed[key] {
			return fmt.Errorf("%w: unsupported argument %s", ErrInvalidMessage, key)
		}
	}
	switch name {
	case CommandModel:
		model, ok := arguments["model"].(string)
		if !ok || strings.TrimSpace(model) == "" || len(arguments) != 1 {
			return fmt.Errorf("%w: model requires a non-empty model argument", ErrInvalidMessage)
		}
	case CommandUsage:
		if len(arguments) != 0 {
			return fmt.Errorf("%w: usage does not accept arguments", ErrInvalidMessage)
		}
	case CommandRewind:
		userMessageID, idOK := arguments["user_message_id"].(string)
		confirmed, confirmedOK := arguments["confirmed"].(bool)
		if !idOK || !confirmedOK || !confirmed || len(arguments) != 2 {
			return fmt.Errorf("%w: rewind requires user_message_id and confirmed=true", ErrInvalidMessage)
		}
		parsed, err := uuid.Parse(userMessageID)
		if err != nil || !strings.EqualFold(parsed.String(), userMessageID) {
			return fmt.Errorf("%w: user_message_id must be a valid UUID", ErrInvalidMessage)
		}
	}
	return nil
}

func decodeCommandCatalog(raw json.RawMessage) (CommandCatalog, error) {
	var response struct {
		Commands []struct {
			Name              string   `json:"name"`
			Description       string   `json:"description"`
			ArgumentHint      string   `json:"argument_hint"`
			ArgumentHintCamel string   `json:"argumentHint"`
			Aliases           []string `json:"aliases"`
		} `json:"commands"`
		Models []struct {
			Value              string `json:"value"`
			ResolvedModel      string `json:"resolved_model"`
			ResolvedModelCamel string `json:"resolvedModel"`
			DisplayName        string `json:"display_name"`
			DisplayNameCamel   string `json:"displayName"`
			Description        string `json:"description"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return CommandCatalog{}, fmt.Errorf("decode initialize response: %w", err)
	}
	catalog := CommandCatalog{Commands: []CommandDescriptor{}, Models: []ModelDescriptor{}}
	var rewind *CommandDescriptor
	for _, command := range response.Commands {
		if command.Name != CommandModel && command.Name != CommandUsage && command.Name != CommandRewind {
			continue
		}
		hint := command.ArgumentHint
		if hint == "" {
			hint = command.ArgumentHintCamel
		}
		aliases := command.Aliases
		if aliases == nil {
			aliases = []string{}
		}
		descriptor := CommandDescriptor{Name: command.Name, Description: command.Description, ArgumentHint: hint, Aliases: aliases, Builtin: true}
		if command.Name == CommandRewind {
			copy := descriptor
			rewind = &copy
			continue
		}
		catalog.Commands = append(catalog.Commands, descriptor)
	}
	if rewind == nil {
		rewind = &CommandDescriptor{Name: CommandRewind, ArgumentHint: "<user_message_id>", Aliases: []string{}, Builtin: true}
	}
	rewind.Description = "Restore files to a user message checkpoint; conversation history is not reverted."
	if rewind.ArgumentHint == "" {
		rewind.ArgumentHint = "<user_message_id>"
	}
	if rewind.Aliases == nil {
		rewind.Aliases = []string{}
	}
	rewind.Builtin = true
	catalog.Commands = append(catalog.Commands, *rewind)
	for _, model := range response.Models {
		resolved := model.ResolvedModel
		if resolved == "" {
			resolved = model.ResolvedModelCamel
		}
		displayName := model.DisplayName
		if displayName == "" {
			displayName = model.DisplayNameCamel
		}
		catalog.Models = append(catalog.Models, ModelDescriptor{Value: model.Value, ResolvedModel: resolved, DisplayName: displayName, Description: model.Description})
	}
	return catalog, nil
}

func decodeUsageResult(raw json.RawMessage) (UsageCommandResult, error) {
	var response struct {
		Session             json.RawMessage `json:"session"`
		SubscriptionType    string          `json:"subscription_type"`
		RateLimits          json.RawMessage `json:"rate_limits"`
		RateLimitsCamel     json.RawMessage `json:"rateLimits"`
		RateLimitsAvailable *bool           `json:"rate_limits_available"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return UsageCommandResult{}, fmt.Errorf("decode get_usage response: %w", err)
	}
	sessionRaw := raw
	if len(response.Session) > 0 && !bytes.Equal(bytes.TrimSpace(response.Session), []byte("null")) {
		sessionRaw = response.Session
	}
	var session struct {
		TotalCostUSD       float64         `json:"total_cost_usd"`
		TotalAPIDurationMS int64           `json:"total_api_duration_ms"`
		TotalDurationMS    int64           `json:"total_duration_ms"`
		TotalLinesAdded    int64           `json:"total_lines_added"`
		TotalLinesRemoved  int64           `json:"total_lines_removed"`
		ModelUsage         json.RawMessage `json:"model_usage"`
		ModelUsageCamel    json.RawMessage `json:"modelUsage"`
	}
	if err := json.Unmarshal(sessionRaw, &session); err != nil {
		return UsageCommandResult{}, fmt.Errorf("decode get_usage session: %w", err)
	}
	modelUsageRaw := session.ModelUsage
	if len(modelUsageRaw) == 0 {
		modelUsageRaw = session.ModelUsageCamel
	}
	modelUsage, err := decodeModelUsageMap(modelUsageRaw)
	if err != nil {
		return UsageCommandResult{}, fmt.Errorf("decode model usage: %w", err)
	}
	if modelUsage == nil {
		modelUsage = make(map[string]ModelUsage)
	}
	rateLimits := response.RateLimits
	if len(rateLimits) == 0 {
		rateLimits = response.RateLimitsCamel
	}
	available := len(rateLimits) > 0 && !bytes.Equal(bytes.TrimSpace(rateLimits), []byte("null"))
	if response.RateLimitsAvailable != nil {
		available = *response.RateLimitsAvailable
	}
	if !available {
		rateLimits = nil
	}
	return UsageCommandResult{
		Session: SessionUsage{
			TotalCostUSD: session.TotalCostUSD, TotalAPIDurationMS: session.TotalAPIDurationMS, TotalDurationMS: session.TotalDurationMS,
			TotalLinesAdded: session.TotalLinesAdded, TotalLinesRemoved: session.TotalLinesRemoved, ModelUsage: modelUsage,
		},
		SubscriptionType: response.SubscriptionType, RateLimitsAvailable: available, RateLimits: rateLimits,
	}, nil
}

type modelUsageWire struct {
	InputTokens                   int64    `json:"input_tokens"`
	InputTokensCamel              *int64   `json:"inputTokens"`
	OutputTokens                  int64    `json:"output_tokens"`
	OutputTokensCamel             *int64   `json:"outputTokens"`
	CacheReadInputTokens          int64    `json:"cache_read_input_tokens"`
	CacheReadInputTokensCamel     *int64   `json:"cacheReadInputTokens"`
	CacheCreationInputTokens      int64    `json:"cache_creation_input_tokens"`
	CacheCreationInputTokensCamel *int64   `json:"cacheCreationInputTokens"`
	WebSearchRequests             int64    `json:"web_search_requests"`
	WebSearchRequestsCamel        *int64   `json:"webSearchRequests"`
	CostUSD                       float64  `json:"cost_usd"`
	CostUSDCamel                  *float64 `json:"costUSD"`
	ContextWindow                 int64    `json:"context_window"`
	ContextWindowCamel            *int64   `json:"contextWindow"`
}

func (w modelUsageWire) normalize() ModelUsage {
	result := ModelUsage{
		InputTokens: w.InputTokens, OutputTokens: w.OutputTokens, CacheReadInputTokens: w.CacheReadInputTokens,
		CacheCreationInputTokens: w.CacheCreationInputTokens, WebSearchRequests: w.WebSearchRequests, CostUSD: w.CostUSD, ContextWindow: w.ContextWindow,
	}
	if w.InputTokensCamel != nil {
		result.InputTokens = *w.InputTokensCamel
	}
	if w.OutputTokensCamel != nil {
		result.OutputTokens = *w.OutputTokensCamel
	}
	if w.CacheReadInputTokensCamel != nil {
		result.CacheReadInputTokens = *w.CacheReadInputTokensCamel
	}
	if w.CacheCreationInputTokensCamel != nil {
		result.CacheCreationInputTokens = *w.CacheCreationInputTokensCamel
	}
	if w.WebSearchRequestsCamel != nil {
		result.WebSearchRequests = *w.WebSearchRequestsCamel
	}
	if w.CostUSDCamel != nil {
		result.CostUSD = *w.CostUSDCamel
	}
	if w.ContextWindowCamel != nil {
		result.ContextWindow = *w.ContextWindowCamel
	}
	return result
}

func decodeModelUsageMap(raw json.RawMessage) (map[string]ModelUsage, error) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	var wire map[string]modelUsageWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, err
	}
	result := make(map[string]ModelUsage, len(wire))
	for model, usage := range wire {
		result[model] = usage.normalize()
	}
	return result, nil
}

type rewindResultWire struct {
	CanRewind         *bool    `json:"can_rewind"`
	CanRewindCamel    *bool    `json:"canRewind"`
	FilesChanged      []string `json:"files_changed"`
	FilesChangedCamel []string `json:"filesChanged"`
	Insertions        *int64   `json:"insertions"`
	Deletions         *int64   `json:"deletions"`
	SkippedLinks      *int64   `json:"skipped_links"`
	SkippedLinksCamel *int64   `json:"skippedLinks"`
}

func mergeRewindResult(result *RewindResult, raw json.RawMessage) error {
	var wire rewindResultWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return fmt.Errorf("decode rewind_files response: %w", err)
	}
	canRewind := wire.CanRewind
	if canRewind == nil {
		canRewind = wire.CanRewindCamel
	}
	if canRewind != nil {
		result.CanRewind = *canRewind
	}
	filesChanged := wire.FilesChanged
	if filesChanged == nil {
		filesChanged = wire.FilesChangedCamel
	}
	if filesChanged != nil {
		result.FilesChanged = filesChanged
	}
	if wire.Insertions != nil {
		result.Insertions = *wire.Insertions
	}
	if wire.Deletions != nil {
		result.Deletions = *wire.Deletions
	}
	skippedLinks := wire.SkippedLinks
	if skippedLinks == nil {
		skippedLinks = wire.SkippedLinksCamel
	}
	if skippedLinks != nil {
		result.SkippedLinks = *skippedLinks
	}
	return nil
}

func commandError(code, message string, cause error) error {
	return &chatCommandError{code: code, message: message, cause: cause}
}

type chatCommandError struct {
	code    string
	message string
	cause   error
}

func (e *chatCommandError) Error() string { return e.message }
func (e *chatCommandError) Unwrap() error { return e.cause }

func commandErrorCode(err error) string {
	var coded *chatCommandError
	if errors.As(err, &coded) && coded.code != "" {
		return coded.code
	}
	switch {
	case errors.Is(err, ErrCommandUnsupported):
		return "COMMAND_UNSUPPORTED"
	case errors.Is(err, ErrCommandTimeout):
		return "CHAT_COMMAND_TIMEOUT"
	case errors.Is(err, ErrBusy):
		return "CHAT_BUSY"
	case errors.Is(err, ErrInvalidMessage):
		return "INVALID_MESSAGE"
	default:
		return "CHAT_COMMAND_FAILED"
	}
}
