package executor

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

type KMLToolCall struct {
	Tool string            `json:"tool"`
	Args map[string]string `json:"args"`
}

func ParseKML(kmlText string) ([]KMLToolCall, error) {
	trimmed := strings.TrimSpace(kmlText)
	if trimmed == "" {
		return nil, nil
	}

	// Wrap in a synthetic root element so fragments with multiple sibling tags are well-formed XML
	wrapped := fmt.Sprintf("<kml_root>%s</kml_root>", trimmed)
	decoder := xml.NewDecoder(bytes.NewReader([]byte(wrapped)))

	var toolCalls []KMLToolCall
	var inTool bool
	var currentTool string
	var currentArgs map[string]string
	var currentTag string
	var currentText strings.Builder

	for {
		token, err := decoder.Token()
		if err != nil {
			if err == io.EOF {
				break
			}
			return nil, fmt.Errorf("failed to parse KML: %w", err)
		}

		switch elem := token.(type) {
		case xml.StartElement:
			if elem.Name.Local == "tool" {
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
				currentTag = elem.Name.Local
				currentText.Reset()
			}

		case xml.CharData:
			if inTool && currentTag != "" {
				currentText.Write(elem)
			}

		case xml.EndElement:
			if elem.Name.Local == "tool" {
				if inTool && currentTool != "" {
					toolCalls = append(toolCalls, KMLToolCall{
						Tool: currentTool,
						Args: currentArgs,
					})
				}
				inTool = false
				currentTool = ""
				currentArgs = nil
			} else if inTool && currentTag != "" {
				if elem.Name.Local == currentTag {
					currentArgs[currentTag] = strings.TrimSpace(currentText.String())
					currentTag = ""
					currentText.Reset()
				}
			}
		}
	}

	return toolCalls, nil
}
