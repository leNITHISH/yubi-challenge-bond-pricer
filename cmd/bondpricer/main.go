// Command bondpricer is the CLI entry point. It parses arguments and prints
// results; all pricing logic lives in the packages under src/.
package main

import (
	"fmt"
	"os"
)

const usage = `usage: bondpricer <command>

commands:
  version   print the version and exit
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version":
		fmt.Println("bondpricer 0.0.0 (P0 skeleton: no pricing commands yet)")
	default:
		fmt.Fprintf(os.Stderr, "bondpricer: unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
}
