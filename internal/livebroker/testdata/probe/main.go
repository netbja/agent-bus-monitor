// probe says why livebroker refuses its argument, and nothing when it does not.
package main

import (
	"fmt"
	"os"

	"github.com/netbja/agent-bus-monitor/internal/livebroker"
)

func main() {
	if err := livebroker.Refuse(os.Args[1]); err != nil {
		fmt.Println(err)
	}
}
