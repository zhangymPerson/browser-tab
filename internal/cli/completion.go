package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

// completionSetup is what `btab completion` prints when called without a
// shell name: instead of leaking cobra's "accepts 1 arg(s), received 0" it
// tells you exactly what to paste into each shell.
const completionSetup = `先用 echo $SHELL 确认自己在哪个 shell，再执行对应那一行。

当前会话生效：
  bash        eval "$(btab completion bash)"
  zsh         source <(btab completion zsh)
  fish        btab completion fish | source
  powershell  btab completion powershell | Out-String | Invoke-Expression

永久生效（把对应的一行写进启动文件）：
  bash        echo 'eval "$(btab completion bash)"' >> ~/.bashrc   # macOS 登录 shell 写到 ~/.bash_profile
  zsh         echo 'source <(btab completion zsh)' >> ~/.zshrc
  fish        btab completion fish > ~/.config/fish/completions/btab.fish
  powershell  btab completion powershell >> $PROFILE
`

// completionCmd generates shell completion scripts. Cobra's built-in
// generator is used; this wrapper validates the shell name up front so
// an unsupported shell is a hard error.
func completionCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "completion <bash|zsh|fish|powershell>",
		Short: "生成 shell 补全脚本（不带参数则打印安装方法）",
		Long:  "生成 shell 补全脚本。\n\n不带参数时打印各 shell 的安装方法：\n\n" + completionSetup,
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			if len(args) == 0 {
				fmt.Fprint(out, completionSetup)
				return nil
			}
			root := cmd.Root()
			switch args[0] {
			case "bash":
				return root.GenBashCompletionV2(out, true)
			case "zsh":
				// compdef 由 compinit 定义；裸 zsh（或 rc 里没跑 compinit）
				// 直接 source 会报 "command not found: compdef"，所以先补一次，
				// 让 `source <(btab completion zsh)` 在任何 zsh 里都能用。
				fmt.Fprintln(out, "if ! type compdef >/dev/null 2>&1; then autoload -Uz compinit && compinit; fi")
				return root.GenZshCompletion(out)
			case "fish":
				return root.GenFishCompletion(out, true)
			case "powershell":
				return root.GenPowerShellCompletionWithDesc(out)
			}
			return fmt.Errorf("不支持的 shell %q（支持 bash/zsh/fish/powershell），运行 `btab completion` 查看安装方法", args[0])
		},
	}
	return c
}
