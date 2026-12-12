// Command agw-agent 管理 Agent 凭证。
//
// 凭证只能在服务端本机签发：明文 token 只在创建时打印一次，服务端只存它的
// hash。这样即使数据库泄露，也无法反推出任何 Agent 的凭证。
//
// 用法：
//
//	agw-agent issue  <agent_id> [--db PATH] [--name NAME] [--platform P]
//	agw-agent list   [--db PATH]
//	agw-agent revoke <agent_id> [--db PATH]
//
// 环境变量 AGW_DB 可代替 --db，默认 data/agw.db。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/attention-gateway/server/internal/fileperm"
	"github.com/attention-gateway/server/internal/store"
)

func main() {
	fileperm.RestrictProcessUmask()

	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "agw-agent: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		return fmt.Errorf("missing subcommand")
	}
	switch args[0] {
	case "issue":
		return issue(args[1:])
	case "list":
		return list(args[1:])
	case "revoke":
		return revoke(args[1:])
	case "-h", "--help", "help":
		usage()
		return nil
	default:
		usage()
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `agw-agent — 管理 Agent 凭证

用法:
  agw-agent issue  <agent_id> [--db PATH] [--name NAME] [--platform P]
  agw-agent list   [--db PATH]
  agw-agent revoke <agent_id> [--db PATH]

issue  为指定 agent_id 签发一条新凭证，明文 token 只打印这一次。
list   列出所有凭证（不含 token）。
revoke 撤销一条凭证；已撤销的凭证再调用 MCP 会收到 401。

凭证与设备用的 AGW_TOKEN 是两套体系，互不通用。
`)
}

// parseSubcommand 把「子命令后的参数」拆成：前 want 个位置参数 + 其余交给 flag 集解析。
//
// 标准库 flag 遇到第一个非 flag 参数就停止，导致 `issue tester --db PATH`
// 会把 --db PATH 当成位置参数。这里先把位置参数挪到后面再解析。
func parseSubcommand(fs *flag.FlagSet, args []string, want int, usage string) ([]string, error) {
	var positional, flags []string
	for _, a := range args {
		if len(positional) < want && !strings.HasPrefix(a, "-") {
			positional = append(positional, a)
			continue
		}
		flags = append(flags, a)
	}
	if len(positional) < want {
		return nil, fmt.Errorf("usage: agw-agent %s", usage)
	}
	if err := fs.Parse(append(flags, positional...)); err != nil {
		return nil, err
	}
	return positional, nil
}

func openStore(dbPath string) (*store.Store, error) {
	if dbPath == "" {
		dbPath = os.Getenv("AGW_DB")
	}
	if dbPath == "" {
		dbPath = "data/agw.db"
	}
	return store.Open(dbPath)
}

func issue(args []string) error {
	fs := flag.NewFlagSet("issue", flag.ContinueOnError)
	db := fs.String("db", "", "SQLite 数据库路径（默认读 AGW_DB，再默认 data/agw.db）")
	name := fs.String("name", "", "Agent 显示名（可选）")
	platform := fs.String("platform", "", "Agent 平台标识（可选）")
	// flag 包在第一个非 flag 参数处停止解析，所以先取出 <agent_id> 再解析其余参数，
	// 这样 `issue tester --db PATH` 和 `issue --db PATH tester` 都能用。
	rest, err := parseSubcommand(fs, args, 1, "issue <agent_id> [flags]")
	if err != nil {
		return err
	}
	_ = rest
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: agw-agent issue <agent_id> [flags]")
	}
	agentID := fs.Arg(0)

	st, err := openStore(*db)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx := context.Background()
	// 先确保 Agent 身份存在，这样 list_agents 能看到它。
	if _, err := st.UpsertAgent(ctx, store.Agent{
		AgentID:  agentID,
		Name:     *name,
		Platform: *platform,
	}); err != nil {
		return fmt.Errorf("register agent: %w", err)
	}

	cred, token, err := st.IssueAgentCredential(ctx, agentID)
	if err != nil {
		return fmt.Errorf("issue credential: %w", err)
	}

	fmt.Printf("已为 agent %q 签发凭证。\n\n", cred.AgentID)
	fmt.Printf("  token:  %s\n\n", token)
	fmt.Printf("这把 token 只显示这一次，服务端只保存它的 hash。\n")
	fmt.Printf("请立刻交给该 Agent，并写进它的 MCP 客户端配置：\n\n")
	fmt.Printf("  {\n")
	fmt.Printf("    \"mcpServers\": {\n")
	fmt.Printf("      \"are-you-busy\": {\n")
	fmt.Printf("        \"type\": \"http\",\n")
	fmt.Printf("        \"url\": \"http://<网关地址>:8787/mcp\",\n")
	fmt.Printf("        \"headers\": { \"Authorization\": \"Bearer %s\" }\n", token)
	fmt.Printf("      }\n")
	fmt.Printf("    }\n")
	fmt.Printf("  }\n\n")
	fmt.Printf("凭证 id: %s\n", cred.ID)
	return nil
}

func list(args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	db := fs.String("db", "", "SQLite 数据库路径")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("usage: agw-agent list [--db PATH]")
	}

	st, err := openStore(*db)
	if err != nil {
		return err
	}
	defer st.Close()

	creds, err := st.ListAgentCredentials(context.Background())
	if err != nil {
		return err
	}
	if len(creds) == 0 {
		fmt.Println("还没有任何 Agent 凭证。用 `agw-agent issue <agent_id>` 签发一条。")
		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "AGENT\t状态\t创建时间\t最后使用")
	for _, c := range creds {
		state := "有效"
		if c.RevokedAt != nil {
			state = "已撤销"
		}
		// last_used_at 在创建时就等于创建时间（store 契约），零值只可能来自老数据。
		lastUsed := "从未"
		if !c.LastUsedAt.IsZero() {
			lastUsed = c.LastUsedAt.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n",
			c.AgentID, state,
			c.CreatedAt.UTC().Format(time.RFC3339), lastUsed)
	}
	return w.Flush()
}

func revoke(args []string) error {
	fs := flag.NewFlagSet("revoke", flag.ContinueOnError)
	db := fs.String("db", "", "SQLite 数据库路径")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if _, err := parseSubcommand(fs, args, 1, "revoke <agent_id> [--db PATH]"); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: agw-agent revoke <agent_id> [--db PATH]")
	}
	agentID := fs.Arg(0)

	st, err := openStore(*db)
	if err != nil {
		return err
	}
	defer st.Close()

	// 撤销是幂等的：重复撤销返回同一条已撤销的凭证，不报错。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := st.RevokeAgentCredential(ctx, agentID); err != nil {
		return err
	}
	fmt.Printf("已撤销 agent %q 的凭证。它此后的 MCP 请求会收到 401。\n", agentID)
	return nil
}
