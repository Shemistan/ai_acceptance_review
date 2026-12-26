// Trusted source embedded by checks. The generated build adds the ephemeral
// channel key in a separate file. A standalone build cannot send requests.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/Shemistan/taskcheck/internal/checks/probe"
)

var key []byte

func main() {
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	c, err := probe.Channel(key)
	if err != nil {
		os.Exit(2)
	}
	data, err := probe.Open(c, os.Args[1], nil)
	var req probe.Request
	if err != nil || json.Unmarshal(data, &req) != nil {
		os.Exit(2)
	}
	response, err := req.Do(context.Background())
	if err != nil {
		os.Exit(1)
	}
	data, err = json.Marshal(response)
	if err != nil {
		os.Exit(2)
	}
	fmt.Println(probe.Seal(c, data, []byte(os.Args[1])))
}
