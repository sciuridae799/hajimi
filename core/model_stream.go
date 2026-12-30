package core

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// 两种协议都要先拼好完整工具参数，再进入现有的只读工具校验。
type streamEvent struct {
	Type  string
	Error json.RawMessage
	Index int
	Block object `json:"content_block"`
	Delta struct {
		Text        string
		StopReason  string `json:"stop_reason"`
		PartialJSON string `json:"partial_json"`
	}
	Choices []struct {
		Index  int
		Finish string `json:"finish_reason"`
		Delta  struct {
			Content   string
			Reasoning string `json:"reasoning_content"`
			Calls     []struct {
				Index int
				toolCall
			} `json:"tool_calls"`
		}
	}
}

func readModelStream(r io.Reader, claude bool, reply *modelReply) error {
	scan := bufio.NewScanner(io.LimitReader(r, 16<<20))
	scan.Buffer(nil, 2<<20)
	var text, reason strings.Builder
	var finish string
	var calls []toolCall
	var blocks []object
	var input strings.Builder
	complete := false
	invalid := errors.New("模型流式响应格式错误")
	for scan.Scan() {
		payload, ok := strings.CutPrefix(scan.Text(), "data:")
		if !ok {
			continue
		}
		payload = strings.TrimSpace(payload)
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			complete = true
			break
		}
		var evt streamEvent
		if json.Unmarshal([]byte(payload), &evt) != nil {
			return invalid
		}
		if evt.Type == "error" || len(evt.Error) > 0 && string(evt.Error) != "null" {
			return errors.New("模型在输出中途报错")
		}
		if claude {
			switch evt.Type {
			case "content_block_start":
				if evt.Index != len(blocks) || evt.Index >= 32 || evt.Block == nil {
					return invalid
				}
				blocks = append(blocks, evt.Block)
				input.Reset()
				text.Reset()
			case "content_block_delta":
				if evt.Index != len(blocks)-1 || evt.Index < 0 {
					return invalid
				}
				input.WriteString(evt.Delta.PartialJSON)
				text.WriteString(evt.Delta.Text)
			case "content_block_stop":
				if evt.Index != len(blocks)-1 || evt.Index < 0 {
					return invalid
				}
				b := blocks[evt.Index]
				if b["type"] == "text" {
					b["text"] = field(b, "text") + text.String()
				}
				if b["type"] == "tool_use" && input.Len() > 0 {
					var v object
					if json.Unmarshal([]byte(input.String()), &v) != nil {
						return invalid
					}
					b["input"] = v
				}
			case "message_delta":
				reply.StopReason = evt.Delta.StopReason
			case "message_stop":
				complete = true
			}
			if complete {
				break
			}
			continue
		}
		for _, choice := range evt.Choices {
			if choice.Index != 0 {
				continue
			}
			if choice.Finish != "" {
				finish = choice.Finish
				complete = true
			}
			delta := choice.Delta
			text.WriteString(delta.Content)
			reason.WriteString(delta.Reasoning)
			for _, part := range delta.Calls {
				if part.Index < 0 || part.Index >= 8 {
					return invalid
				}
				for len(calls) <= part.Index {
					calls = append(calls, toolCall{})
				}
				call := &calls[part.Index]
				call.ID += part.ID
				call.Function.Name += part.Function.Name
				call.Function.Arguments += part.Function.Arguments
			}
		}
	}
	if err := scan.Err(); err != nil {
		return err
	}
	if !complete {
		return errors.New("模型流意外中断，未执行未完成的工具请求")
	}
	if claude {
		reply.Content, _ = json.Marshal(blocks)
	} else {
		reply.Choices = append(reply.Choices, modelChoiceReply{Finish: finish})
		msg := &reply.Choices[0].Message
		msg.Content, _ = json.Marshal(text.String())
		msg.Reasoning = reason.String()
		msg.Calls = calls
	}
	return nil
}
