package singbox

import (
	"maps"
	"strconv"
)

// rulesJSON 先保留手工规则顺序，再从直连路由补齐域名和 geosite-cn。IP 规则不能用于解析前的域名判断。
func (d *DNSConfig) rulesJSON(directRules []RuleEntry) []map[string]any {
	var rules []map[string]any
	seen := make(map[string]bool)
	for _, r := range d.Rules {
		match := map[string]any{}
		for field, value := range map[string]string{
			"domain": r.Domain, "domain_suffix": r.DomainSuffix, "domain_keyword": r.DomainKeyword,
		} {
			if items := SplitRuleValue(value); len(items) > 0 {
				match[field] = items
				for _, item := range items {
					seen[field+"\x00"+item] = true
				}
			}
		}
		if len(match) == 0 {
			continue
		}
		if backup, ok := d.DomesticDoHBackup(r); ok {
			rules = appendDNSRace(rules, match, r.Server, backup.Tag)
		}
		match["action"], match["server"] = "route", r.Server
		rules = append(rules, match)
	}

	target := d.directDNSTarget()
	if target != "" {
		domains := map[string]any{}
		var geoCN bool
		for _, r := range directRules {
			switch r.MatchType {
			case MatchRuleSet:
				if r.RuleSet != nil && r.RuleSet.Tag == GeoCNTag && r.RuleSet.MihomoBehavior != "ipcidr" {
					geoCN = true
				}
			case MatchDomain:
				field, err := matchField(r.MatchType, r.MatchMethod)
				if err != nil {
					continue // 路由渲染负责报告无效匹配方式。
				}
				items, _ := domains[field].([]string)
				for _, value := range SplitRuleValue(r.Value) {
					key := field + "\x00" + value
					if !seen[key] {
						seen[key] = true
						items = append(items, value)
					}
				}
				if len(items) > 0 {
					domains[field] = items
				}
			}
		}
		addDirect := func(match map[string]any) {
			if target == aliDoH.Tag && d.hasDomesticDoHPair() {
				rules = appendDNSRace(rules, match, target, dnsPodDoH.Tag)
			}
			match["action"], match["server"] = "route", target
			rules = append(rules, match)
		}
		if len(domains) > 0 {
			addDirect(domains)
		}
		if geoCN {
			addDirect(map[string]any{"rule_set": []string{GeoCNTag}})
		}
	}
	if backup, ok := d.RemoteDoHBackup(); ok {
		rules = appendDNSRace(rules, map[string]any{}, d.Final, backup.Tag)
	}
	return rules
}

// directDNSTarget 优先使用直连加密 DNS，避免把仅用于引导解析的合成 local 当作国内 DNS。
func (d *DNSConfig) directDNSTarget() string {
	var target string
	for _, s := range d.Servers {
		if s.IsDirectEncrypted() {
			target = s.Tag
			break
		}
	}
	if target == "" {
		tag, synthetic := d.DirectResolver()
		if synthetic {
			return ""
		}
		target = tag
	}
	if target == d.Final || (d.Final == "" && target == d.Servers[0].Tag) {
		return ""
	}
	return target
}

// appendDNSRace 用 sing-box 1.14 的两次 evaluate 并发查询，优先返回首个成功响应。
// 两者都失败时由紧随的原 route 或 dns.final 处理，国内域名不会继续落入海外规则。
func appendDNSRace(rules []map[string]any, match map[string]any, primary, secondary string) []map[string]any {
	prefix := "dns-" + strconv.Itoa(len(rules)) + "-"
	for _, server := range []string{primary, secondary} {
		query := maps.Clone(match)
		query["action"], query["server"], query["tag"] = "evaluate", server, prefix+server
		rules = append(rules, query)
	}
	for _, server := range []string{primary, secondary} {
		rules = append(rules, map[string]any{
			"action": "respond", "match_response": prefix + server, "response_rcode": "NOERROR", "race": true,
		})
	}
	return rules
}
