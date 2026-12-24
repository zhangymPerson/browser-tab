package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"browser-tab/internal/llm"

	"github.com/spf13/cobra"
)

// llmSampleText is the one-shot payload `btab llm test` sends: small,
// deterministic, and link-bearing so the reply exercises the real
// extraction prompt end to end.
const llmSampleText = "把这条存一下：https://go.dev/doc/ 是 Go 官方文档"

func llmCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "llm",
		Short: "LLM 诊断（连通性、配置、真实报错）",
	}
	cmd.AddCommand(llmTestCmd())
	return cmd
}

// llmTestCmd performs one real chat/completions round trip and prints
// either the extracted links or the endpoint's actual error, so "LLM
// 不可用" is no longer a dead end.
func llmTestCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "test [文本]",
		Short: "测试 LLM 配置，失败时打印真实错误",
		Long: `向配置的 LLM 端点发送一次真实请求，验证 endpoint / api_key / model 是否可用。

成功：打印耗时与提取到的链接。
失败：打印真实原因（HTTP 状态码 + 响应体片段、解析错误、网络错误），退出码 1。

端点、Key、模型来自 btab config show 显示的同一份配置。`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(cmd)
			if err != nil {
				return err
			}
			text := llmSampleText
			if len(args) == 1 {
				text = args[0]
			}

			client := llm.New(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel, cfg.LLMTimeout)
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "endpoint: POST %s\n", client.Endpoint())
			fmt.Fprintf(out, "model:    %s（timeout %s）\n", cfg.LLMModel, cfg.LLMTimeout)
			fmt.Fprintf(out, "api_key:  %s\n", maskAPIKey(cfg.LLMAPIKey))

			if cfg.LLMAPIKey == "" {
				return errors.New("LLM 未启用：未配置 llm_api_key（配置文件 llm_api_key 或环境变量 BTAB_LLM_API_KEY）")
			}

			start := time.Now()
			resp, err := client.ExtractLinks(context.Background(), text)
			elapsed := time.Since(start).Round(time.Millisecond)
			if err != nil {
				return fmt.Errorf("LLM 测试失败（耗时 %s）: %w", elapsed, err)
			}
			if len(resp.Links) == 0 {
				return fmt.Errorf("LLM 连通但未返回任何链接（耗时 %s），模型输出与约定 JSON 不符", elapsed)
			}

			fmt.Fprintf(out, "结果:     成功，耗时 %s，返回 %d 条链接\n", elapsed, len(resp.Links))
			for _, l := range resp.Links {
				line := "  - " + l.URL
				if l.Title != "" {
					line += "  " + l.Title
				}
				if len(l.Tags) > 0 {
					line += "  [" + strings.Join(l.Tags, ", ") + "]"
				}
				fmt.Fprintln(out, line)
			}
			return nil
		},
	}
	return c
}
