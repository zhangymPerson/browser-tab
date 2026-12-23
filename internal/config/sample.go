package config

// Sample is the documented example configuration, printed by
// `btab config sample` and written by `btab config init`. It must stay
// valid TOML and its keys must match the viper keys in Load (see
// docs/requirements.md §配置).
const Sample = `# btab 配置文件示例
#
# 配置优先级（高 → 低）：命令行参数 > 环境变量 > 本文件 > 内置默认值。
# 每个键都有对应的环境变量（BTAB_ 前缀）与命令行参数，可任选一层覆盖。
#
# 默认配置文件路径（与 yazi / bat / fd 等工具一致，遵循 XDG 约定）：
#   Linux / macOS: $XDG_CONFIG_HOME/btab/config.toml（默认 ~/.config/btab/config.toml）
#   Windows:       %APPDATA%\btab\config.toml
# 可通过环境变量 BTAB_CONFIG 或 --config 参数指定其他位置。

# SQLite 数据库路径。留空则用默认值：
#   Linux / macOS: $XDG_DATA_HOME/btab/btab.db（默认 ~/.local/share/btab/btab.db）
#   Windows:       %APPDATA%\btab\btab.db
# 环境变量：BTAB_DB    命令行：--db
db = ""

# LLM 端点（OpenAI 兼容协议）。默认 OpenAI，可换成 DeepSeek / Moonshot /
# Ollama（如 http://localhost:11434/v1）等任意兼容端点。
# 环境变量：BTAB_LLM_BASE_URL
llm_base_url = "https://api.openai.com/v1"

# LLM API Key。留空 = 不启用 LLM，全程离线正则模式。
# 环境变量：BTAB_LLM_API_KEY
# 注意：启用后粘贴内容会发送到上面配置的端点；介意隐私请用 --no-llm 强制离线。
llm_api_key = ""

# LLM 模型名。
# 环境变量：BTAB_LLM_MODEL
llm_model = "gpt-4o-mini"

# LLM 请求超时（Go duration 格式，如 30s / 1m）。
# 环境变量：BTAB_LLM_TIMEOUT
llm_timeout = "30s"
`
