package receipts_test

import (
	"fmt"
	"os"

	"github.com/nicolasacchi/clicore/receipts"
)

// The shape of a main function that keeps a receipt. With cobra, the names come
// from the command that ran:
//
//	cmd, err := root.ExecuteC()
//	var flags []string
//	cmd.Flags().Visit(func(f *pflag.Flag) { flags = append(flags, f.Name) })
//	call.SetCommand(cmd.CommandPath(), flags)
func Example() {
	run := func(call *receipts.Call) int {
		call.SetCommand("tool items list", []string{"limit"})
		n, _ := fmt.Println(`[1,2]`)
		call.AddOutput(n)
		return 0
	}

	call := receipts.Start("tool", "v1.0.0")
	code := run(call)
	call.Finish(code) // before os.Exit, which skips deferred calls
	if code != 0 {
		os.Exit(code)
	}
	// Output: [1,2]
}
