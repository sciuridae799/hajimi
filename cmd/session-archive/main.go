// 离线兑换 QQ 会话格式。目标必须是全新的目录，不能覆盖线上状态。
package main

import (
	"fmt"
	"hajimi-go/core"
	"os"
)

func main() {
	if len(os.Args) != 4 || (os.Args[1] != "import" && os.Args[1] != "export") {
		fmt.Fprintln(os.Stderr, "用法：session-archive import|export 来源索引.json 新目录")
		os.Exit(2)
	}
	n, e := core.SessionArchive(os.Args[1], os.Args[2], os.Args[3])
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	fmt.Println("已转换 QQ 会话数", n)
}
