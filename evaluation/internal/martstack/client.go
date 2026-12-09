package martstack

// The MCP client and OA browser steps below are a minimal copy of
// evaluation/cmd/final-v5-adapter (client.go, oa.go, provision.go): that code
// lives in package main and cannot be imported. The request/OA/Grant path is
// the same public one: request_data_task as alice over MCP, alice submits the
// OA draft, bob approves it in the OA, the Gateway activates the task on the
// signed callback.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
)

// MCPClient calls Gateway tools over MCP as one bearer principal.
type MCPClient struct {
	URL   string
	Token string
	HTTP  *http.Client
	next  atomic.Int64
}

// CallError is a structured tool error.
type CallError struct{ Code, Message, Reason string }

func (err *CallError) Error() string { return err.Code + ": " + err.Message }

// Call invokes tool with arguments and decodes the structured result into
// output (numbers as json.Number).
func (client *MCPClient) Call(ctx context.Context, tool string, arguments, output any) error {
	payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": client.next.Add(1), "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": arguments}})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, client.URL, strings.NewReader(string(payload)))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+client.Token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	response, err := client.HTTP.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 64<<20))
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("MCP HTTP status %d", response.StatusCode)
	}
	var rpc struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error,omitempty"`
	}
	if err := json.Unmarshal(body, &rpc); err != nil {
		return err
	}
	if rpc.Error != nil {
		return fmt.Errorf("MCP RPC error %d: %s", rpc.Error.Code, rpc.Error.Message)
	}
	var result struct {
		IsError           bool            `json:"isError"`
		StructuredContent json.RawMessage `json:"structuredContent"`
		Content           []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(rpc.Result, &result); err != nil {
		return err
	}
	if result.IsError {
		var structured struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
				Reason  string `json:"reason"`
			} `json:"error"`
		}
		if json.Unmarshal(result.StructuredContent, &structured) == nil && structured.Error.Code != "" {
			return &CallError{Code: structured.Error.Code, Message: structured.Error.Message, Reason: structured.Error.Reason}
		}
		text := ""
		for _, content := range result.Content {
			text += content.Text
		}
		return fmt.Errorf("tool returned an unstructured error: %.300s", text)
	}
	if len(result.StructuredContent) == 0 || string(result.StructuredContent) == "null" {
		return errors.New("tool omitted structured content")
	}
	decoder := json.NewDecoder(strings.NewReader(string(result.StructuredContent)))
	decoder.UseNumber()
	return decoder.Decode(output)
}

// IsPendingArtifact reports the CONFLICT a settled result answers while its
// canonical Parquet is still being promoted; the same request_id may be
// retried and charges nothing new. Both forms the Gateway uses: "…正在恢复；
// 请使用相同 request_id 重试" for the first answer and "…正在恢复；请稍后重试"
// while promotion is still running.
func IsPendingArtifact(err error) bool {
	var structured *CallError
	return errors.As(err, &structured) && structured.Code == "CONFLICT" && strings.Contains(structured.Message, "正在恢复")
}

// OAAccount is one OA browser session.
type OAAccount struct {
	BaseURL, Username, Password string
	client                      *http.Client
}

var csrfPattern = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

func (account *OAAccount) login(ctx context.Context) error {
	jar, _ := cookiejar.New(nil)
	account.client = &http.Client{Jar: jar, Timeout: 60 * time.Second}
	page, _, err := httpGet(ctx, account.client, account.BaseURL+"/login")
	if err != nil {
		return err
	}
	match := csrfPattern.FindSubmatch(page)
	if len(match) != 2 {
		return errors.New("OA login page omitted CSRF token")
	}
	_, finalURL, err := httpPostForm(ctx, account.client, account.BaseURL+"/login",
		url.Values{"csrf": {string(match[1])}, "username": {account.Username}, "password": {account.Password}})
	if err != nil {
		return err
	}
	if strings.HasSuffix(mustPath(finalURL), "/login") {
		return fmt.Errorf("OA login for %s failed", account.Username)
	}
	return nil
}

// action performs one authenticated OA browser action on a draft (submit, decision).
func (account *OAAccount) action(ctx context.Context, draftID, action string, values url.Values) error {
	if account.client == nil {
		if err := account.login(ctx); err != nil {
			return err
		}
	}
	taskURL := account.BaseURL + "/tasks/" + url.PathEscape(draftID)
	page, finalURL, err := httpGet(ctx, account.client, taskURL)
	if err != nil {
		return err
	}
	if strings.HasSuffix(mustPath(finalURL), "/login") {
		return errors.New("OA session landed on the login page")
	}
	match := csrfPattern.FindSubmatch(page)
	if len(match) != 2 {
		return errors.New("OA task page omitted CSRF token")
	}
	values.Set("csrf", string(match[1]))
	_, finalURL, err = httpPostForm(ctx, account.client, taskURL+"/"+action, values)
	if err != nil {
		return err
	}
	if strings.HasSuffix(mustPath(finalURL), "/login") {
		return errors.New("OA session landed on the login page")
	}
	return nil
}

func mustPath(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return parsed.Path
}

func httpGet(ctx context.Context, client *http.Client, target string) ([]byte, string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, "", err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if response.StatusCode != http.StatusOK {
		return nil, response.Request.URL.String(), fmt.Errorf("GET %s returned %d", target, response.StatusCode)
	}
	return body, response.Request.URL.String(), err
}

func httpPostForm(ctx context.Context, client *http.Client, target string, values url.Values) ([]byte, string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(values.Encode()))
	if err != nil {
		return nil, "", err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := client.Do(request)
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if response.StatusCode < 200 || response.StatusCode >= 400 {
		return nil, response.Request.URL.String(), fmt.Errorf("POST %s returned %d", target, response.StatusCode)
	}
	return body, response.Request.URL.String(), err
}

// ProvisionedTask is request_data_task's answer.
type ProvisionedTask struct {
	TaskID        string         `json:"task_id"`
	OAURL         string         `json:"oa_url"`
	RootTaskID    string         `json:"root_task_id"`
	BudgetProfile string         `json:"budget_profile"`
	Budget        map[string]any `json:"budget"`
}

// TaskRequest is what request_data_task asks for.
type TaskRequest struct {
	Objective string
	Products  []string
	Columns   map[string][]string
	Scopes    map[string]any
}

// ProvisionTask obtains an ACTIVE task through request_data_task and the OA.
func ProvisionTask(ctx context.Context, alice *MCPClient, aliceOA, bobOA *OAAccount, want TaskRequest) (ProvisionedTask, error) {
	var created ProvisionedTask
	if err := alice.Call(ctx, "request_data_task", map[string]any{
		"objective": want.Objective, "data_products": want.Products, "columns": want.Columns, "scopes": want.Scopes,
	}, &created); err != nil {
		return ProvisionedTask{}, fmt.Errorf("request_data_task: %w", err)
	}
	if created.TaskID == "" || created.OAURL == "" {
		return ProvisionedTask{}, errors.New("request_data_task omitted the task or its OA draft")
	}
	draftID := created.OAURL[strings.LastIndex(created.OAURL, "/")+1:]
	if err := aliceOA.action(ctx, draftID, "submit", url.Values{}); err != nil {
		return ProvisionedTask{}, fmt.Errorf("OA submit: %w", err)
	}
	if err := WaitTask(ctx, alice, created.TaskID, "AWAITING_APPROVAL"); err != nil {
		return ProvisionedTask{}, err
	}
	if err := bobOA.action(ctx, draftID, "decision", url.Values{"decision": {"approved"}}); err != nil {
		return ProvisionedTask{}, fmt.Errorf("OA approve: %w", err)
	}
	if err := WaitTask(ctx, alice, created.TaskID, "ACTIVE"); err != nil {
		return ProvisionedTask{}, err
	}
	return created, nil
}

// WaitTask polls get_task_status until the task reaches expected.
func WaitTask(ctx context.Context, alice *MCPClient, taskID, expected string) error {
	deadline := time.Now().Add(2 * time.Minute)
	last := "UNOBSERVED"
	for time.Now().Before(deadline) {
		var status struct {
			State string `json:"state"`
		}
		if err := alice.Call(ctx, "get_task_status", map[string]string{"task_id": taskID}, &status); err == nil {
			last = status.State
			if status.State == expected {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return fmt.Errorf("task %s did not reach %s (last %s)", taskID, expected, last)
}
