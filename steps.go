package executor

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

type KMLStep struct {
	Index     int               `json:"index"`
	Type      string            `json:"type"` // "plan", "tool", "summary", "status"
	Status    string            `json:"status"` // "pending", "running", "completed", "failed"
	Content   string            `json:"content,omitempty"`
	PlanItems []string          `json:"planItems,omitempty"`
	Tool      string            `json:"tool,omitempty"`
	Args      map[string]string `json:"args,omitempty"`
	Result    *ExecutionResult  `json:"result,omitempty"`
}

// GetSteps parses KML in order, placing <plan> first (if present),
// followed by each <tool> step, and then <summary> / <status>.
func GetSteps(kmlText string) ([]KMLStep, error) {
	trimmed := strings.TrimSpace(kmlText)
	if trimmed == "" {
		return nil, nil
	}

	wrapped := fmt.Sprintf("<kml_root>%s</kml_root>", sanitizeKML(trimmed))
	decoder := xml.NewDecoder(bytes.NewReader([]byte(wrapped)))

	var planSteps []KMLStep
	var toolSteps []KMLStep
	var trailingSteps []KMLStep

	var inTool bool
	var currentTool string
	var currentArgs map[string]string
	var currentToolTag string
	var toolText strings.Builder

	var topTag string
	var topText strings.Builder

	for {
		token, err := decoder.Token()
		if err != nil {
			if err == io.EOF {
				break
			}
			return nil, fmt.Errorf("failed to parse KML steps: %w", err)
		}

		switch elem := token.(type) {
		case xml.StartElement:
			name := strings.ToLower(elem.Name.Local)
			if name == "tool" {
				inTool = true
				currentTool = ""
				currentArgs = make(map[string]string)
				for _, attr := range elem.Attr {
					if attr.Name.Local == "name" {
						currentTool = attr.Value
						break
					}
				}
			} else if inTool {
				currentToolTag = elem.Name.Local
				toolText.Reset()
			} else if name == "plan" || name == "summary" || name == "status" {
				topTag = name
				topText.Reset()
			}

		case xml.CharData:
			if inTool && currentToolTag != "" {
				toolText.Write(elem)
			} else if topTag != "" {
				topText.Write(elem)
			}

		case xml.EndElement:
			name := strings.ToLower(elem.Name.Local)
			if name == "tool" {
				if inTool && currentTool != "" {
					toolSteps = append(toolSteps, KMLStep{
						Type:   "tool",
						Status: "pending",
						Tool:   currentTool,
						Args:   currentArgs,
					})
				}
				inTool = false
				currentTool = ""
				currentArgs = nil
			} else if inTool && currentToolTag != "" {
				if elem.Name.Local == currentToolTag {
					currentArgs[currentToolTag] = strings.TrimSpace(toolText.String())
					currentToolTag = ""
					toolText.Reset()
				}
			} else if topTag != "" && name == topTag {
				content := strings.TrimSpace(topText.String())
				if content != "" {
					switch topTag {
					case "plan":
						planSteps = append(planSteps, KMLStep{
							Type:      "plan",
							Status:    "completed",
							Content:   content,
							PlanItems: splitPlanItems(content),
						})
					case "summary", "status":
						trailingSteps = append(trailingSteps, KMLStep{
							Type:    topTag,
							Status:  "completed",
							Content: content,
						})
					}
				}
				topTag = ""
				topText.Reset()
			}
		}
	}

	steps := make([]KMLStep, 0, len(planSteps)+len(toolSteps)+len(trailingSteps))
	steps = append(steps, planSteps...)
	steps = append(steps, toolSteps...)
	steps = append(steps, trailingSteps...)
	for i := range steps {
		steps[i].Index = i
	}
	return steps, nil
}

func splitPlanItems(planText string) []string {
	rawLines := strings.Split(strings.ReplaceAll(planText, "\r\n", "\n"), "\n")
	var items []string
	for _, line := range rawLines {
		t := strings.TrimSpace(line)
		if t != "" {
			items = append(items, t)
		}
	}
	return items
}

// GetSteps parses KML into ordered steps (<plan> first, then <tool> steps, then <summary>/<status>).
func (e *KyronixExecuter) GetSteps(kml string) ([]KMLStep, error) {
	return GetSteps(kml)
}

// ExecuteWithSteps emits <plan> and pending steps to onStep immediately while executing
// each tool step-by-step and emitting running/completed/failed transitions.
func (e *KyronixExecuter) ExecuteWithSteps(
	ctx context.Context,
	kml string,
	onStep func(step KMLStep),
	basePathOverride ...string,
) ([]ExecutionResult, error) {
	steps, err := GetSteps(kml)
	if err != nil {
		return nil, err
	}

	bp := e.basePath
	if len(basePathOverride) > 0 && basePathOverride[0] != "" {
		bp = basePathOverride[0]
	}

	// Emit <plan> and pending tool steps upfront so UIs can render the plan before execution finishes.
	if onStep != nil {
		for _, st := range steps {
			if st.Type == "plan" || st.Type == "tool" {
				onStep(st)
			}
		}
	}

	var results []ExecutionResult
	for _, st := range steps {
		if st.Type == "summary" || st.Type == "status" {
			if onStep != nil {
				onStep(st)
			}
			continue
		}
		if st.Type != "tool" {
			continue
		}

		if onStep != nil {
			running := st
			running.Status = "running"
			onStep(running)
		}

		argsCopy := make(map[string]string, len(st.Args))
		for k, v := range st.Args {
			if bp != "" && (k == "path" || k == "source" || k == "destination" || k == "directory" || k == "cwd") {
				argsCopy[k] = resolvePath(bp, v)
			} else {
				argsCopy[k] = v
			}
		}

		var res ExecutionResult
		if pErr := e.perm.CheckCommandPermission(ctx, st.Tool, argsCopy); pErr != nil {
			res = ExecutionResult{
				Tool:    st.Tool,
				Args:    argsCopy,
				Success: false,
				Error:   pErr.Error(),
			}
		} else {
			handler, hErr := e.registry.Get(st.Tool)
			if hErr != nil {
				res = ExecutionResult{
					Tool:    st.Tool,
					Args:    argsCopy,
					Success: false,
					Error:   hErr.Error(),
				}
			} else {
				out, execErr := handler(ctx, argsCopy)
				if execErr != nil {
					res = ExecutionResult{
						Tool:    st.Tool,
						Args:    argsCopy,
						Output:  out,
						Success: false,
						Error:   execErr.Error(),
					}
				} else {
					res = ExecutionResult{
						Tool:    st.Tool,
						Args:    argsCopy,
						Output:  out,
						Success: true,
					}
				}
			}
		}

		results = append(results, res)

		if onStep != nil {
			doneStep := st
			if res.Success {
				doneStep.Status = "completed"
			} else {
				doneStep.Status = "failed"
			}
			resCopy := res
			doneStep.Result = &resCopy
			onStep(doneStep)
		}
	}

	return results, nil
}

type AgentTurnFunc func(ctx context.Context, input string) (string, error)

type LoopOptions struct {
	MaxTurns int
	BasePath string
	OnStep   func(step KMLStep)
	OnTurn   func(turn int, kmlResponse string)
}

// RunAgentLoop continuously invokes sendTurn, extracts <plan> and <tool> steps,
// executes tools step-by-step, and feeds <tool_result> back until no more tools are emitted.
func (e *KyronixExecuter) RunAgentLoop(
	ctx context.Context,
	initialPrompt string,
	sendTurn AgentTurnFunc,
	opts ...LoopOptions,
) ([]ExecutionResult, error) {
	var opt LoopOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	if opt.MaxTurns <= 0 {
		opt.MaxTurns = 10
	}

	var allResults []ExecutionResult
	currentInput := initialPrompt

	for turn := 1; turn <= opt.MaxTurns; turn++ {
		kmlResp, err := sendTurn(ctx, currentInput)
		if err != nil {
			return allResults, err
		}
		if opt.OnTurn != nil {
			opt.OnTurn(turn, kmlResp)
		}

		var turnResults []ExecutionResult
		if opt.BasePath != "" {
			turnResults, err = e.ExecuteWithSteps(ctx, kmlResp, opt.OnStep, opt.BasePath)
		} else {
			turnResults, err = e.ExecuteWithSteps(ctx, kmlResp, opt.OnStep)
		}
		if err != nil {
			return allResults, err
		}

		if len(turnResults) == 0 {
			break
		}
		allResults = append(allResults, turnResults...)

		var sb strings.Builder
		sb.WriteString("Local tool execution results:\n")
		for _, r := range turnResults {
			sb.WriteString(fmt.Sprintf("<tool_result name=%q success=%t>\n%s\n%s</tool_result>\n", r.Tool, r.Success, r.Output, r.Error))
		}
		currentInput = sb.String()
	}

	return allResults, nil
}
