package lang

func init() {
	for zh, english := range map[string]string{
		"已保存的交易账户":  "Saved trading accounts",
		"默认账户":      "Default account",
		"新增 API 账户": "New API account",
		"设为默认交易账户":  "Use as default trading account",
		"账户名称":      "Account name",
		"选择一个账户进行编辑；图表真实交易使用默认账户。": "Select an account to edit; chart trading uses the default account.",
		"还没有账户，点下面的「新增 API 账户」开始。": "No accounts yet. Tap New API account below to begin.",
		"账户参数": "Account settings",
		"市场与环境须与交易所实际账户一致。": "Market and environment must match your exchange account.",
		"市场":     "Market",
		"账户类型":   "Account type",
		"API 密钥": "API credentials",
		"Coinbase 使用 Advanced Trade 的 API Key Name 与 PEM 格式 EC 私钥；仅支持现货，无 Passphrase。": "Coinbase uses the Advanced Trade API Key Name and a PEM EC private key; spot only, no Passphrase.",
		"Kraken 使用 API Key 与 Base64 API Secret；仅支持现货，无 Passphrase。":                    "Kraken uses an API Key and base64 API Secret; spot only, no Passphrase.",

		"Hyperliquid 使用钱包地址与私钥：API Key 填 0x 地址，API Secret 填私钥；无 Passphrase。":                                           "Hyperliquid uses a wallet address and private key: put the 0x address in API Key and the private key in API Secret; no Passphrase.",
		"Coinbase API Key 填完整的 organizations/.../apiKeys/... 名称；API Secret 填 PEM EC 或 base64 Ed25519 私钥；无 Passphrase。": "Coinbase uses the full organizations/.../apiKeys/... key name; put a PEM EC or base64 Ed25519 private key in API Secret; no Passphrase.",
		"Kraken Futures 使用 API Key 与 Base64 密钥：API Secret 填 base64 密钥；无 Passphrase。":                                   "Kraken Futures uses an API Key and a base64 secret: put the base64 secret in API Secret; no Passphrase.",

		"还没有 API Key？":           "No API key yet?",
		"申请 API":                 "Apply for API",
		"Binance API 管理":         "Binance API management",
		"OKX API 管理":             "OKX API management",
		"Bitget API 管理":          "Bitget API management",
		"Bybit API 管理":           "Bybit API management",
		"Gate API 管理":            "Gate API management",
		"Hyperliquid API Wallet": "Hyperliquid API wallet",
		"Coinbase API 管理":        "Coinbase API management",
		"Kraken API 管理":          "Kraken API management",
		"Coinbase International": "Coinbase International",

		"已配置多个账户，请选择一个默认账户用于图表真实交易": "Choose a default account for chart trading when multiple accounts are saved",
		"先保存账户，再设为默认交易账户":           "Save this account before making it the default",
		"默认交易账户已保存，图表真实交易将使用此账户":    "Default saved. Chart trading will use this account",
		"交易账户：%s":           "Trading account: %s",
		"当前持仓":              "Current position",
		"账户余额 %s · 当前权益 %s": "Account balance %s · Current equity %s",
		"暂无当前持仓":            "No current position",
		"%s · %s · 持仓数量 %s": "%s · %s · Position amount %s",
		"开仓价 %s · 当前价 %s":   "Entry %s · Current price %s",
		"持仓未实现盈亏 %s":        "Position unrealized PnL %s",
	} {
		en[zh] = english
	}
}
