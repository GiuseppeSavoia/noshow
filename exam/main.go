// Command exam measures noshow and three simpler rules on public arrival times that played no part in designing any of them.
//
//	go run ./exam fetch    download the data (about 35 requests, once)
//	go run ./exam score    print the results
package main

import (
	"fmt"
	"os"
)

func main() {
	var err error
	switch {
	case len(os.Args) == 2 && os.Args[1] == "fetch":
		err = fetch()
	case len(os.Args) == 2 && os.Args[1] == "score":
		err = report(os.Stdout)
	default:
		err = fmt.Errorf("use: go run ./exam fetch | score")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "exam:", err)
		os.Exit(1)
	}
}
