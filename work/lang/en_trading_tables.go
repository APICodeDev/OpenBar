package lang

// The exchange dialog's tables, form and confirmation.
func init() {
	for zh, english := range map[string]string{
		"不勾选时只能查询，不能下单、撤单或平仓": "Unchecked, you can only look: no orders, cancels or closes",
		"先勾选下方的「本次会话启用交易」":    "Check Enable trading for this session below first",
		"默认":          "Default",
		"全仓":          "Cross",
		"逐仓":          "Isolated",
		"环境":          "Environment",
		"类型":          "Type",
		"数量单位":        "Amount in",
		"保证金模式":       "Margin mode",
		"持仓方向":        "Position side",
		"资产":          "Asset",
		"可用":          "Available",
		"冻结":          "Locked",
		"总额":          "Total",
		"已成交":         "Filled",
		"触发价":         "Trigger",
		"保证金":         "Margin",
		"标记价":         "Mark price",
		"未实现盈亏":       "Unrealized P&L",
		"交易账户":        "Account",
		"计价币":         "Quote currency",
		"按基础币数量 · %s": "By base amount · %s",
		"按计价币金额 · %s": "By quote amount · %s",
		"无法获取 %s 的行情价，请改用限价或按基础币数量输入":         "No market price for %s; use a limit order or enter a base amount",
		"无法获取 %s 的行情价，无法换算 Bitget 市价买入金额":     "No market price for %s; cannot convert the Bitget market buy amount",
		"基础币 %s，计价币 %s；永续会按交易所规则自动换算，无需输入张数。": "Base %s, quote %s; perpetuals convert automatically, no contract count needed.",
		"Bitget 现货市价买入按行情价自动换算为计价币金额提交。":      "Bitget spot market buys are submitted as a quote amount converted at the market price.",
	} {
		en[zh] = english
	}
}
