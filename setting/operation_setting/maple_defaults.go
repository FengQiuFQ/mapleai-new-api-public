package operation_setting

// This deployment sells credit at par: one unit of the local currency buys one
// USD of quota, and amounts are displayed at the same 1:1 rate, matching the
// upstream it resells. These are only the defaults for a database that has
// never stored these options; a value saved from the admin console still wins.
func init() {
	Price = 1
	USDExchangeRate = 1
	// No documentation site by default: the "Docs" entry appears once the
	// operator sets their own link in the general settings.
	generalSetting.DocsLink = ""
}
