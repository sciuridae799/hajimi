package core_test

import (
	"fmt"

	"hajimi-go/core"
)

func ExampleParseIncoming() {
	msg := core.Incoming{Text: "/a fork 到哪了", IsGroup: true, AtBot: true}
	cmd, ok := core.ParseIncoming(msg)
	if ok {
		fmt.Println(cmd.Kind, cmd.Argument)
	}

	msg.AtBot = false
	_, ok = core.ParseIncoming(msg)
	fmt.Println(ok)
	// Output:
	// ForkSide 到哪了
	// false
}
