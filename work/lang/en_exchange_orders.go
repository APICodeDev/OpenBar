package lang

func init() {
	for zh, enText := range map[string]string{
		"没有可导出的订单": "No orders to export",
		"查询信息":     "Query info",
		"导出时间":     "Exported at",
		"Bitget 账户模式不匹配：这组 API 属于经典账户，请把此账户的账户模式改为 Classic（经典）后重试。原始返回：%s": "Bitget account mode mismatch: these API keys belong to a classic account. Set this profile's account mode to Classic and retry. Venue reply: %s",
		"留空查询所有订单": "Leave empty to query all orders",
		"订单品种筛选":   "Order symbol filter",
		"留空查询所有订单；填写交易所原生品种代码则只显示该标的，如 %s": "Leave empty to query all orders; enter an exchange-native symbol to filter, e.g. %s",
		"留空查询全部持仓": "Leave empty to query all positions",
		"持仓品种筛选":   "Position symbol filter",
		"留空显示所有持仓；填写交易所原生品种代码则只显示该标的": "Leave empty to show every position; enter an exchange-native symbol to filter",
		"显示全部品种的当前有效挂单":               "Showing all working orders across every symbol",
		"把当前查询到的订单导出为 Excel 文件":       "Export the orders currently shown to an Excel file",
		"当前没有有效挂单":                    "No working orders",
		"保存账户配置":                      "Save account configuration",
		"交易所原生品种代码":                   "Exchange symbol",
		"订单类型":                        "Order type",
		"挂单价格":                        "Order price",
		"成交数量":                        "Filled",
		"成交盈亏":                        "Closed PnL",
		"当前挂单":                        "Open orders",
		"平均交易":                        "Avg trade",
	} {
		en[zh] = enText
	}
}
