package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/lmy375/agent-web/agent-one"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}

func runNew(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := newFlagSet("new", stderr)
	common := addCommonFlags(fs)
	agent := fs.String("agent", "", "agent kind to run the session")
	cwd := fs.String("cwd", "", "working directory for the session; defaults to --root-dir")
	model := fs.String("model", "", "model id for the session")
	var sets stringList
	fs.Var(&sets, "set", "agent setting as key=value (repeatable)")
	prompt := fs.String("prompt", "", "initial prompt; - reads stdin")
	jsonOut := fs.Bool("json", false, "print JSON, or newline-delimited events with --prompt")
	if ok, code := parseFlags(fs, args); !ok {
		return code
	}
	if *cwd == "" {
		*cwd = common.rootDir
	}
	if *agent == "" {
		fmt.Fprintln(stderr, "error: --agent is required")
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "error: unexpected arguments: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}
	options := agentone.ThreadOptions{}
	if *model != "" {
		value := *model
		options.Model = &value
	}
	for _, setting := range sets {
		key, value, ok := strings.Cut(setting, "=")
		if !ok || strings.TrimSpace(key) == "" {
			fmt.Fprintf(stderr, "error: --set expects key=value, got %q\n", setting)
			return 2
		}
		options.Set(strings.TrimSpace(key), value)
	}
	text := *prompt
	if text == "-" {
		raw, err := io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "error: read stdin: %v\n", err)
			return 1
		}
		text = strings.TrimRight(string(raw), "\n")
	}
	if *prompt != "" && text == "" {
		fmt.Fprintln(stderr, "error: prompt is empty")
		return 2
	}
	ctx, cancel := signalContext()
	defer cancel()
	svc, err := common.open()
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	defer svc.Close()
	thread, err := svc.CreateThread(ctx, agentone.CreateThreadRequest{
		AgentKind: agentone.AgentKind(*agent),
		Cwd:       *cwd,
		Options:   options,
	})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if *prompt == "" {
		if *jsonOut {
			return writeJSON(stdout, stderr, thread)
		}
		fmt.Fprintf(stdout, "created %s (%s) cwd=%s\n", thread.ThreadID, thread.AgentKind, thread.Cwd)
		return 0
	}
	events, unsubscribe := svc.Hub().Subscribe(thread.ThreadID)
	defer unsubscribe()
	command := agentone.ClientCommand{
		Type:            agentone.CmdPrompt,
		ClientMessageID: protocol.NewID(),
		Text:            text,
	}
	if err := svc.Handle(ctx, thread.ThreadID, command); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return streamTurn(ctx, svc, thread.ThreadID, command.ClientMessageID, events, *jsonOut, stdin, stdout, stderr)
}

func streamTurn(
	ctx context.Context,
	svc *agentone.Service,
	threadID, clientMessageID string,
	events <-chan agentone.ServerEvent,
	jsonOut bool,
	stdin io.Reader,
	stdout, stderr io.Writer,
) int {
	var encoder *json.Encoder
	if jsonOut {
		encoder = json.NewEncoder(stdout)
	}
	reader := bufio.NewReader(stdin)
	printedText := false
	for {
		select {
		case <-ctx.Done():
			_ = svc.Handle(context.Background(), threadID, agentone.ClientCommand{Type: agentone.CmdInterrupt})
			fmt.Fprintln(stderr, "interrupted")
			return 130
		case event, ok := <-events:
			if !ok {
				fmt.Fprintln(stderr, "event stream closed")
				return 1
			}
			if jsonOut {
				if err := encoder.Encode(event); err != nil {
					fmt.Fprintf(stderr, "error: %v\n", err)
					return 1
				}
			}
			switch e := event.(type) {
			case agentone.AgentMessageChunkEvent:
				if !jsonOut {
					fmt.Fprint(stdout, e.Content.Text)
					printedText = true
				}
			case agentone.AgentThoughtChunkEvent:
				if !jsonOut {
					fmt.Fprint(stderr, e.Content.Text)
				}
			case agentone.ToolCallEvent:
				if !jsonOut {
					fmt.Fprintf(stderr, "\n[tool] %s\n", e.Title)
				}
			case agentone.InteractionRequestEvent:
				decision := askInteraction(reader, e.Request, stderr)
				if err := svc.Handle(ctx, threadID, agentone.ClientCommand{
					Type:      agentone.CmdInteractionResponse,
					RequestID: e.Request.RequestID,
					Decision:  decision,
				}); err != nil {
					fmt.Fprintf(stderr, "interaction response failed: %v\n", err)
				}
			case agentone.NoticeEvent:
				if !jsonOut {
					fmt.Fprintf(stderr, "\nnotice: %s\n", e.Message)
				}
			case agentone.ErrorEvent:
				if !jsonOut {
					fmt.Fprintf(stderr, "\nerror: %s\n", e.Message)
				}
				if e.Fatal {
					if printedText && !jsonOut {
						fmt.Fprintln(stdout)
					}
					return 1
				}
			case agentone.TurnFinishedEvent:
				if e.ClientMessageID != clientMessageID {
					continue
				}
				if printedText && !jsonOut {
					fmt.Fprintln(stdout)
				}
				switch e.Summary.Status {
				case agentone.TurnCompleted:
					return 0
				case agentone.TurnInterrupted:
					return 130
				default:
					return 1
				}
			}
		}
	}
}

func askInteraction(reader *bufio.Reader, request agentone.InteractionRequest, stderr io.Writer) agentone.InteractionDecision {
	switch payload := request.Payload.(type) {
	case agentone.PermissionPayload:
		fmt.Fprintf(stderr, "\npermission: %s %s\nAllow? [y/N]: ", payload.ToolName, string(payload.ToolInput))
		line, err := readLine(reader)
		if err != nil || !isYes(line) {
			return agentone.InteractionDecision{Type: agentone.DecisionDeny, Message: "denied from agent-one cli"}
		}
		return agentone.InteractionDecision{Type: agentone.DecisionAllow}
	case agentone.PlanPayload:
		fmt.Fprintf(stderr, "\nplan:\n%s\nApprove plan? [y/N]: ", payload.PlanMarkdown)
		line, err := readLine(reader)
		if err != nil || !isYes(line) {
			return agentone.InteractionDecision{Type: agentone.DecisionDeny, Message: "plan rejected from agent-one cli"}
		}
		return agentone.InteractionDecision{Type: agentone.DecisionAllow}
	case agentone.QuestionPayload:
		return askQuestions(reader, payload, stderr)
	default:
		return agentone.InteractionDecision{Type: agentone.DecisionDeny, Message: "unsupported interaction"}
	}
}

func askQuestions(reader *bufio.Reader, payload agentone.QuestionPayload, stderr io.Writer) agentone.InteractionDecision {
	answers := make([]agentone.QuestionAnswer, 0, len(payload.Questions))
	for _, question := range payload.Questions {
		fmt.Fprintf(stderr, "\n%s\n", question.Prompt)
		for i, option := range question.Options {
			fmt.Fprintf(stderr, "  %d) %s", i+1, option.Label)
			if option.Description != nil && *option.Description != "" {
				fmt.Fprintf(stderr, " - %s", *option.Description)
			}
			fmt.Fprintln(stderr)
		}
		if len(question.Options) > 0 {
			if question.MultiSelect {
				fmt.Fprint(stderr, "Answer (comma separated numbers or text): ")
			} else {
				fmt.Fprint(stderr, "Answer (number or text): ")
			}
		} else {
			fmt.Fprint(stderr, "Answer: ")
		}
		line, err := readLine(reader)
		if err != nil || strings.TrimSpace(line) == "" {
			return agentone.InteractionDecision{Type: agentone.DecisionDeny, Message: "cancelled from agent-one cli"}
		}
		chosen, ok := resolveQuestionAnswer(question, line)
		if !ok {
			return agentone.InteractionDecision{Type: agentone.DecisionDeny, Message: "invalid answer from agent-one cli"}
		}
		answers = append(answers, agentone.QuestionAnswer{QuestionID: question.ID, Answers: chosen})
	}
	return agentone.InteractionDecision{Type: agentone.DecisionAnswer, Answers: answers}
}

func resolveQuestionAnswer(question agentone.Question, line string) ([]string, bool) {
	if len(question.Options) == 0 {
		return []string{strings.TrimSpace(line)}, true
	}
	tokens := strings.Split(line, ",")
	if !question.MultiSelect && len(tokens) != 1 {
		return nil, false
	}
	answers := make([]string, 0, len(tokens))
	for _, token := range tokens {
		token = strings.TrimSpace(token)
		if token == "" {
			return nil, false
		}
		if index, err := strconv.Atoi(token); err == nil {
			if index < 1 || index > len(question.Options) {
				return nil, false
			}
			answers = append(answers, question.Options[index-1].Label)
			continue
		}
		matched := ""
		for _, option := range question.Options {
			if strings.EqualFold(option.Label, token) {
				matched = option.Label
				break
			}
		}
		if matched == "" {
			if question.MultiSelect {
				return nil, false
			}
			answers = append(answers, token)
			continue
		}
		answers = append(answers, matched)
	}
	return answers, len(answers) > 0
}

func readLine(reader *bufio.Reader) (string, error) {
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func isYes(line string) bool {
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "y" || line == "yes"
}
