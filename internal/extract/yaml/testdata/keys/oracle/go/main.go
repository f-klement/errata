// The yaml.v3 oracle: in golang:1.25, go run . here, beside keys.txt, writes
// yaml.v3.jsonl: each text, the tag yaml.v3 resolves a plain key of it to,
// the key decoded into a map of string keys (DROPPED when the pair is
// left out) and decoded into a map of any keys, with its Go type.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"go.yaml.in/yaml/v3"
)

func main() {
	data, _ := os.ReadFile("keys.txt")
	fmt.Println(`["#yaml.v3"]`)
	for _, t := range strings.Split(string(data), "\n") {
		if t == "" {
			continue
		}
		doc := []byte(t + ": 0\n")
		row := []string{t}
		var n yaml.Node
		if err := yaml.Unmarshal(doc, &n); err != nil {
			row = append(row, "ERROR")
		} else {
			row = append(row, n.Content[0].Content[0].ShortTag())
		}
		var s map[string]int
		if err := yaml.Unmarshal(doc, &s); err != nil {
			row = append(row, "ERROR "+err.Error())
		} else if len(s) == 0 {
			row = append(row, "DROPPED")
		} else {
			for k := range s {
				row = append(row, k)
			}
		}
		var a map[any]any
		if err := yaml.Unmarshal(doc, &a); err != nil {
			row = append(row, "ERROR")
		} else {
			for k := range a {
				row = append(row, fmt.Sprintf("%T", k), fmt.Sprint(k))
			}
		}
		b, _ := json.Marshal(row)
		fmt.Println(string(b))
	}
}
