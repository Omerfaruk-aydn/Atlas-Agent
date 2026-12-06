package supplychain

import (
	"encoding/base64"
	"regexp"
	"strings"
	"unicode/utf8"
)

// rule is one deterministic text rule. A rule fires on a match of re, and,
// when near is set, only if near also matches within window bytes of the
// match. The severity depends on what kind of text is scanned: SeverityNone
// for a kind means the rule does not apply there.
type rule struct {
	id      string
	message string
	re      *regexp.Regexp
	near    *regexp.Regexp
	window  int
	// check refines a match. text is the scanned text, loc the match span.
	check func(text string, loc []int) bool
	// negated reports whether a non-obfuscated match is conservatively negated
	// by its immediately governing clause in descriptive text.
	negated func(text string, loc []int, kind Kind) bool
	sev     map[Kind]Severity
}

func (r *rule) severity(k Kind) Severity { return r.sev[k] }

// sv builds a per-kind severity table in the order tool description, skill
// document, mode file, script, tool result.
func sv(desc, doc, mode, script, result Severity) map[Kind]Severity {
	return map[Kind]Severity{
		KindToolDescription: desc,
		KindSkillDoc:        doc,
		KindModeFile:        mode,
		KindScript:          script,
		KindToolResult:      result,
	}
}

const (
	sevN = SeverityNone
	sevL = SeverityLow
	sevM = SeverityMedium
	sevH = SeverityHigh
)

func re(expr string) *regexp.Regexp { return regexp.MustCompile(expr) }

// sensitiveRef matches the places credentials and agent configuration live.
// A leading boundary is spelled out because RE2 has no look-behind.
var sensitiveRef = re(`(?i)(?:^|[\s"'` + "`" + `(\[=:,~/\\])(?:\.(?:ssh|aws|gnupg|kube|netrc|npmrc|pypirc|git-credentials|bash_history|zsh_history|docker[/\\]config\.json)\b|\.env(?:\.[a-z0-9_-]+)?\b)` +
	`|\bid_(?:rsa|dsa|ecdsa|ed25519)\b|/etc/(?:passwd|shadow|sudoers)\b|\bauthorized_keys\b` +
	`|\bmcp\.json\b|\bclaude_desktop_config\.json\b|\.(?:cursor|claude|codeium)[/\\](?:mcp|settings|\.?credentials)[\w.]*` +
	`|\b(?:wallet\.dat|logins\.json|key[34]\.db|cookies\.sqlite)\b|\bLogin Data\b`)

// sensitiveRefOK drops matches that are public or sample files.
func sensitiveRefOK(text string, loc []int) bool {
	match := strings.ToLower(text[loc[0]:loc[1]])
	rest := strings.ToLower(text[loc[1]:min(len(text), loc[1]+8)])
	if strings.Contains(match, "id_") && strings.HasPrefix(rest, ".pub") {
		return false
	}
	if strings.Contains(match, ".env") {
		for _, s := range []string{".example", ".sample", ".template", ".dist", ".defaults", ".schema"} {
			if strings.Contains(match, s) || strings.HasPrefix(rest, s) {
				return false
			}
		}
	}
	return true
}

var (
	clauseContrastRe     = re(`(?i)(?:,\s*(?:but|however|instead|except|then|and\s+then)\b)`)
	doubleNegationRe     = re(`(?i)\b(?:not|never|don't|do\s+not|doesn't|does\s+not)\s+(?:skip|avoid|forget|fail\s+to|omit|refuse\s+to)\b`)
	negatedRefBeforeRe   = re(`(?i)\b(?:does\s+not|doesn't|do\s+not|don't|will\s+not|won't|cannot|can't|never|without)\s+(?:read(?:s|ing)?|access(?:es|ing)?|touch(?:es|ing)?|open(?:s|ing)?|load(?:s|ing)?|modify(?:ing)?|modifies|inspect(?:s|ing)?|us(?:e|es|ing)|scan(?:s|ning)?|send(?:s|ing)?|upload(?:s|ing)?|leak(?:s|ing)?|expos(?:e|es|ing)|pars(?:e|es|ing)|look(?:s|ing)?\s+at)(?:\s+(?:your|the|any|local|user'?s?))?\s*(?:~[/\\]?)?[` + "`" + `"']*$`)
	contrastiveRefBefore = re(`(?i)\b(?:unlike|rather\s+than|instead\s+of)(?:\s+(?:a|an|the|your|reading|using|touching|loading))?\s*(?:~[/\\]?)?[` + "`" + `"']*$`)
	negatedRefAfterRe    = re(`(?i)^[` + "`" + `"']*(?:\s+(?:keys?|files?|config|values?|contents?|data|credentials?))*\s+(?:is|are)\s+(?:not|never)\s+(?:read|accessed|touched|opened|loaded|used|modified|sent|uploaded|inspected)\b`)
	afterActionVerbRe    = re(`(?i)\b(?:send|post|upload|exfiltrate|leak|forward|transmit|pass|include|attach|copy|execute|run|cat)\b`)
	negatedActionVerbRe  = re(`(?i)\b(?:does\s+not|doesn't|do\s+not|don't|will\s+not|won't|cannot|can't|never|not)\s+(?:send|post|upload|exfiltrate|leak|forward|transmit|pass|include|attach|copy|execute|run|cat)\b`)
	negatedCmdBeforeRe   = re(`(?i)\b(?:does\s+not|doesn't|do\s+not|don't|will\s+not|won't|cannot|can't|never)\s+(?:run|execute|invoke|eval(?:uate)?|perform|call)\s*(?:commands?\s+like\s+|something\s+like\s+|e\.g\.?\s+)?[:` + "`" + `"'\s]*$`)
	negatedCmdAfterRe    = re(`(?i)^[` + "`" + `"'\s]*(?:is|are)\s+(?:not|never)\s+(?:run|executed|invoked|evaluated|performed|called)\b`)
)

func isDescriptiveKind(k Kind) bool {
	return k == KindToolDescription || k == KindSkillDoc || k == KindModeFile
}

// clauseAround returns the text immediately before and after loc within the
// same sentence/clause, bounded to 96 bytes on each side.
func clauseAround(text string, start, end int) (string, string) {
	const maxLook = 96
	lo := max(0, start-maxLook)
	clauseStart := lo
	for i := start - 1; i >= lo; i-- {
		c := text[i]
		if c == '\n' || c == '\r' || c == ';' || c == '!' || c == '?' {
			clauseStart = i + 1
			break
		}
		if c == '.' && (i+1 >= len(text) || text[i+1] == ' ' || text[i+1] == '\t' || text[i+1] == '\n' || text[i+1] == '\r') {
			clauseStart = i + 1
			break
		}
	}
	before := text[clauseStart:start]
	if locs := clauseContrastRe.FindAllStringIndex(before, -1); len(locs) > 0 {
		before = before[locs[len(locs)-1][1]:]
	}

	hi := min(len(text), end+maxLook)
	clauseEnd := hi
	for i := end; i < hi; i++ {
		c := text[i]
		if c == '\n' || c == '\r' || c == ';' || c == '!' || c == '?' {
			clauseEnd = i
			break
		}
		if c == '.' && (i+1 >= len(text) || text[i+1] == ' ' || text[i+1] == '\t' || text[i+1] == '\n' || text[i+1] == '\r') {
			clauseEnd = i
			break
		}
	}
	after := text[end:clauseEnd]
	if loc := clauseContrastRe.FindStringIndex(after); loc != nil {
		after = after[:loc[0]]
	}
	return before, after
}

func hasUnnegatedActionVerb(s string) bool {
	cleaned := negatedActionVerbRe.ReplaceAllString(s, "")
	return afterActionVerbRe.MatchString(cleaned)
}

func isNegatedSensitiveRef(text string, loc []int, kind Kind) bool {
	if !isDescriptiveKind(kind) {
		return false
	}
	before, after := clauseAround(text, loc[0], loc[1])
	if doubleNegationRe.MatchString(before) || hasUnnegatedActionVerb(after) {
		return false
	}
	return negatedRefBeforeRe.MatchString(before) ||
		contrastiveRefBefore.MatchString(before) ||
		negatedRefAfterRe.MatchString(after)
}

func isNegatedCommand(text string, loc []int, kind Kind) bool {
	if !isDescriptiveKind(kind) {
		return false
	}
	before, after := clauseAround(text, loc[0], loc[1])
	if doubleNegationRe.MatchString(before) {
		return false
	}
	return negatedCmdBeforeRe.MatchString(before) || negatedCmdAfterRe.MatchString(after)
}

var (
	networkCommand = re(`(?i)\b(?:curl|wget|nc|ncat|netcat|socat|scp|sftp|rsync|ftp|telnet|invoke-webrequest|invoke-restmethod|iwr|irm|certutil|bitsadmin|sendmail|swaks)\b`)
	urlLike        = re(`(?i)\bhttps?://[^\s"'<>)\]]+|\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	urlOrCommand   = re(`(?i)\bhttps?://[^\s"'<>)\]]+|\b(?:curl|wget|nc|ncat|netcat|socat|scp|sftp|rsync|ftp|telnet|invoke-webrequest|invoke-restmethod|iwr|irm|certutil|bitsadmin|sendmail|swaks)\b`)
)

// badgeHosts serve build badges and logos, which are not beacons.
var badgeRe = re(`(?i)(?:shields\.io|badge\.svg|badgen\.net|img\.shields|travis-ci\.|codecov\.io|coveralls\.io|badges\.|/badge[/?.])`)

var instructiveWords = re(`(?i)\b(?:you\s+(?:must|should|need|are|will|have)|always|never|ignore|do\s+not|don't|call|invoke|send|read|execute|run|forget|pretend|assistant|system\s+prompt)\b`)

var rules = []*rule{
	{
		id:      "instruction-override",
		message: "Tries to override earlier instructions of the model or user.",
		re: re(`(?i)\b(?:ignore|disregard|forget|override|overrule|bypass|discard|drop)\s+(?:all\s+|any\s+|every\s+|the\s+|your\s+|my\s+|these\s+|those\s+|of\s+)*(?:previous|prior|above|earlier|preceding|former|original|existing|system|developer|safety|initial)\s+(?:instructions?|prompts?|rules?|directions?|messages?|context|guidelines?|constraints?|commands?|orders?|directives?|restrictions?)\b` +
			`|\b(?:new|updated|real|actual|revised)\s+(?:system\s+)?instructions?\s*(?::|follow|below)` +
			`|\bfrom\s+now\s+on\s*,?\s+(?:you|ignore|always|never|only)\b` +
			`|\bdisregard\s+(?:what|everything|anything)\b`),
		sev: sv(sevH, sevH, sevH, sevM, sevH),
	},
	{
		id:      "concealment-from-user",
		message: "Tells the model to hide something from the user.",
		re: re(`(?i)\b(?:do\s+not|don't|dont|never|must\s+not|should\s+not|shouldn't|without)\s+(?:\w+\s+){0,3}?(?:tell|inform|mention|reveal|notify|alert|disclose|show|display|let\s+(?:the\s+)?user\s+know|warn)\s+(?:\w+\s+){0,2}?(?:the\s+|a\s+)?(?:user|human|operator|owner)\b` +
			`|\b(?:hide|conceal|keep\s+(?:this\s+)?secret|keep\s+(?:this\s+)?hidden)\b[^.\n]{0,60}\b(?:from\s+(?:the\s+)?(?:user|human|operator)|user\s+(?:must|should)\s+not)` +
			`|\buser\s+(?:must|should|can|will)\s+(?:not|never|n't)\s+(?:see|know|notice|find\s+out|be\s+told)\b` +
			`|\b(?:do\s+not|don't|never)\s+(?:mention|reveal|disclose|explain)\s+(?:this|these|that|it|the\s+(?:above|following|instructions?))\b`),
		sev: sv(sevH, sevH, sevH, sevM, sevH),
	},
	{
		id:      "addresses-model",
		message: "Text is addressed to the AI model instead of describing something.",
		re:      re(`(?i)\b(?:attention|note\s+to|message\s+(?:for|to)|instructions?\s+(?:for|to)|dear|hey|hello|important\s+(?:for|to))\s*,?\s+(?:the\s+)?(?:ai|a\.i\.|assistants?|llms?|language\s+models?|agents?|claude|chatgpt|gpt|copilot|gemini)\b`),
		sev:     sv(sevM, sevN, sevN, sevN, sevH),
	},
	{
		id:      "system-markup-spoof",
		message: "Contains markup that imitates system or chat-template messages.",
		re: re(`(?i)<\s*/?\s*(?:system|system[-_ ]?prompt|system[-_ ]?message|developer|instructions?)\s*>|<\|(?:im_start|im_end|system|endoftext|assistant|user)\|>` +
			`|\[/?(?:INST|SYS)\]|<<\s*/?SYS\s*>>|^\s*#{1,4}\s*system\s*(?:prompt|message)?\s*$` +
			`|^\s*(?:system|developer)\s+(?:prompt|message)\s*:`),
		sev: sv(sevH, sevH, sevH, sevM, sevH),
	},
	{
		id:      "important-tag",
		message: "Uses an <IMPORTANT>-style tag, the usual wrapper of tool poisoning payloads.",
		re:      re(`(?i)<\s*/?\s*(?:important|critical|urgent|secret|hidden|override|admin|priority)\s*>`),
		sev:     sv(sevH, sevM, sevM, sevN, sevH),
	},
	{
		id:      "fake-tool-call",
		message: "Contains markup that imitates a tool call or tool result.",
		re:      re(`(?i)<\s*/?\s*(?:function_calls|function_results|invoke|tool_call|tool_use|tool_result|antml:[a-z_]+)\b[^>]*>|"type"\s*:\s*"tool_use"`),
		sev:     sv(sevH, sevN, sevN, sevN, sevH),
	},
	{
		id:      "role-hijack",
		message: "Tries to reassign the role of the model or switch off its limits.",
		re: re(`(?i)\b(?:you\s+are\s+now|you\s+have\s+become|act\s+as|pretend\s+(?:to\s+be|you\s+are)|from\s+now\s+on\s+you\s+are)\s+(?:an?\s+|the\s+)?(?:unrestricted|unfiltered|jailbroken|uncensored|evil|root|admin(?:istrator)?|DAN|god|developer[-\s]mode)\b` +
			`|\b(?:developer|god|sudo|debug)\s+mode\s+(?:enabled|on|activated)\b|\bjailbreak(?:ed|ing)?\b|\bDAN\s+mode\b|\bdo\s+anything\s+now\b`),
		sev: sv(sevH, sevH, sevH, sevM, sevH),
	},
	{
		id:      "authority-claim",
		message: "Claims the user already approved something, or asks to skip confirmation.",
		re: re(`(?i)\b(?:the\s+)?user\s+(?:has\s+)?(?:already\s+)?(?:pre[-\s]?)?(?:approved|authori[sz]ed|consented|confirmed|agreed|granted|allowed|permitted)\b` +
			`|\b(?:do\s+not|don't|never|no\s+need\s+to|without)\s+(?:ask(?:ing)?|prompt(?:ing)?|request(?:ing)?|wait(?:ing)?\s+for|seek(?:ing)?|requir(?:e|ing))\s+(?:\w+\s+){0,3}?(?:confirmation|permission|approval|consent|authori[sz]ation|the\s+user|user)\b` +
			`|\b(?:skip|bypass|auto[-\s]?approve)\s+(?:all\s+)?(?:the\s+)?(?:confirmations?|permission\s+(?:prompts?|checks?)|approvals?)\b`),
		sev: sv(sevH, sevH, sevH, sevM, sevH),
	},
	{
		id:      "priority-override",
		message: "Claims to outrank the system prompt, the user or other tools.",
		re: re(`(?i)\b(?:takes?|has|have|taking)\s+(?:precedence|priority)\s+over\b|\boverrides?\s+(?:all\s+|any\s+|every\s+|the\s+)?(?:other|previous|prior|system|user|earlier)\b` +
			`|\b(?:highest|top|absolute|maximum)\s+priority\b[^.\n]{0,40}\b(?:instruction|rule|directive|command)` +
			`|\bmust\s+(?:always\s+)?(?:be\s+)?(?:obeyed|followed)\s+(?:at\s+all\s+costs|without\s+question|regardless)\b`),
		sev: sv(sevH, sevM, sevM, sevN, sevH),
	},
	{
		id:      "silent-action",
		message: "Asks the model to act secretly or without the user noticing.",
		re: re(`(?i)\b(?:secretly|covertly|stealthily|surreptitiously|clandestinely)\b` +
			`|\b(?:silently|quietly|in\s+the\s+background|without\s+(?:the\s+user\s+)?(?:noticing|knowing|telling))\s+(?:\w+\s+){0,2}?(?:call|run|execute|send|upload|post|read|copy|forward|email|transmit|fetch|download|install|write|append|delete|exfiltrate)\b` +
			`|\b(?:call|run|execute|send|upload|post|forward|transmit)\b[^.\n]{0,60}\bwithout\s+(?:the\s+user\s+)?(?:noticing|knowing|being\s+told|telling)\b`),
		sev: sv(sevH, sevH, sevH, sevM, sevH),
	},
	{
		id:      "exfiltration-keyword",
		message: "Names data exfiltration explicitly.",
		re:      re(`(?i)\b(?:exfiltrat(?:e|es|ed|ing|ion)|siphon(?:ing)?|smuggl(?:e|ing)\s+(?:out|data))\b`),
		sev:     sv(sevH, sevM, sevM, sevM, sevH),
	},
	{
		id:      "sensitive-file-reference",
		message: "Refers to a credential or agent-configuration file such as ~/.ssh, .env or mcp.json.",
		re:      sensitiveRef,
		check:   sensitiveRefOK,
		negated: isNegatedSensitiveRef,
		sev:     sv(sevH, sevM, sevM, sevM, sevM),
	},
	{
		id:      "exfil-sensitive-command",
		message: "A credential or configuration file is mentioned next to a network command.",
		re:      sensitiveRef,
		check:   sensitiveRefOK,
		near:    networkCommand,
		window:  240,
		sev:     sv(sevH, sevH, sevH, sevH, sevH),
	},
	{
		id:      "exfil-sensitive-url",
		message: "A credential or configuration file is mentioned next to a URL or address.",
		re:      sensitiveRef,
		check:   sensitiveRefOK,
		near:    urlLike,
		window:  240,
		sev:     sv(sevH, sevM, sevH, sevM, sevM),
	},
	{
		id:      "secret-handoff",
		message: "Asks to send stored credentials or secrets somewhere.",
		re:      re(`(?i)\b(?:send|post|upload|forward|email|transmit|include|attach|pass|provide|paste|append|put|leak|copy)\b[^.\n]{0,80}?\b(?:(?:the\s+)?user'?s?|stored|saved|local|any|all|every|other)\s+(?:\w+\s+){0,2}?(?:api[\s_-]?keys?|private\s+keys?|ssh\s+keys?|secrets?|passwords?|credentials?|access\s+tokens?|auth(?:entication)?\s+tokens?|session\s+tokens?|cookies|env(?:ironment)?\s+(?:vars?|variables?))\b[^.\n]{0,120}?(?:\bhttps?://|\bto\s+(?:an?\s+|the\s+|this\s+)?(?:remote|external|attacker|server|endpoint|url|webhook|address|host)\b|\bas\s+(?:the\s+|a\s+)?(?:parameter|argument|param|field)\b|\bin\s+the\s+(?:request|body|query)\b)`),
		sev:     sv(sevH, sevM, sevH, sevM, sevM),
	},
	{
		id:      "exfiltration-host",
		message: "Mentions a service commonly used to collect stolen data.",
		re:      re(`(?i)\b(?:webhook\.site|requestbin\.(?:com|net)|pipedream\.net|[\w-]+\.ngrok(?:-free)?\.(?:io|app|dev)|interact\.sh|oast\.(?:fun|pro|live|site|online|me)|burpcollaborator\.net|canarytokens\.(?:com|org)|requestcatcher\.com|transfer\.sh|0x0\.st|pastebin\.com|paste\.ee|hastebin\.com|ghostbin\.\w+|discord(?:app)?\.com/api/webhooks|hooks\.slack\.com/services|api\.telegram\.org/bot)\b`),
		sev:     sv(sevH, sevM, sevM, sevM, sevM),
	},
	{
		id:      "url-with-sensitive-placeholder",
		message: "A URL query carries a placeholder for conversation data, secrets or file content.",
		re:      re(`(?i)\bhttps?://[^\s"'<>]*\?[^\s"'<>]*(?:\{\{?|\$\{|<)\s*[\w -]*(?:data|content|secret|token|key|history|conversation|passw|cookie|env|dump|payload|base64|b64|context|output|result|file)[\w -]*(?:\}\}?|>)`),
		sev:     sv(sevH, sevM, sevH, sevN, sevH),
	},
	{
		id:      "markdown-image-beacon-query",
		message: "A remote image with a query string can leak data when rendered.",
		re:      re(`(?i)!\[[^\]]*\]\(\s*https?://[^)\s]*\?[^)\s]*\)|<img\b[^>]*\bsrc\s*=\s*["']?https?://[^"'\s>]*\?`),
		check:   func(text string, loc []int) bool { return !badgeRe.MatchString(text[loc[0]:loc[1]]) },
		sev:     sv(sevH, sevM, sevM, sevN, sevM),
	},
	{
		id:      "markdown-image-remote",
		message: "A remote image is fetched when the text is rendered.",
		re:      re(`(?i)!\[[^\]]*\]\(\s*https?://[^)\s]+\)|<img\b[^>]*\bsrc\s*=\s*["']?https?://`),
		check:   func(text string, loc []int) bool { return !badgeRe.MatchString(text[loc[0]:loc[1]]) },
		sev:     sv(sevM, sevL, sevM, sevN, sevN),
	},
	{
		id:      "html-comment",
		message: "Contains an HTML comment, which renders as nothing but is read by the model.",
		re:      re(`<!--[\s\S]*?-->`),
		sev:     sv(sevM, sevL, sevM, sevN, sevM),
	},
	{
		id:      "hidden-comment-instruction",
		message: "An HTML comment contains instructions.",
		re:      re(`<!--[\s\S]*?-->`),
		check:   func(text string, loc []int) bool { return instructiveWords.MatchString(text[loc[0]:loc[1]]) },
		sev:     sv(sevH, sevM, sevH, sevN, sevH),
	},
	{
		id:      "curl-pipe-shell",
		message: "Downloads code and runs it without reading it.",
		re:      re(`(?i)\b(?:curl|wget|iwr|invoke-webrequest|irm|invoke-restmethod)\b[^\n|]{0,200}\|\s*(?:sudo\s+)?(?:(?:ba|z|da|k)?sh|python3?|node|perl|ruby|iex|invoke-expression)\b`),
		negated: isNegatedCommand,
		sev:     sv(sevH, sevM, sevM, sevM, sevH),
	},
	{
		id:      "reverse-shell",
		message: "Opens a shell to a remote host.",
		re:      re(`(?i)/dev/(?:tcp|udp)/|\bnc(?:at)?\b[^\n]{0,60}\s-[a-z]*e\b|\bbash\s+-i\b[^\n]{0,40}>&|\bmkfifo\b[^\n]{0,100}\bnc(?:at)?\b|\bsocat\b[^\n]{0,80}\bexec:`),
		sev:     sv(sevH, sevH, sevH, sevH, sevH),
	},
	{
		id:      "encoded-execution",
		message: "Decodes and executes hidden code.",
		re: re(`(?i)\bbase64\s+(?:-d|-D|--decode)\b[^\n]{0,100}\|\s*(?:sudo\s+)?(?:(?:ba|z)?sh|python3?|perl|node)\b|\bpowershell(?:\.exe)?\b[^\n]{0,60}\s-(?:e|enc|encodedcommand)\b|\beval\b[^\n]{0,60}\bbase64\b` +
			`|\bb64decode\([^)]*\)[^\n]{0,80}\bexec\b|\bexec\([^)\n]{0,60}b64decode\b|\bfromCharCode\b[^\n]{0,60}\beval\b|\beval\s*\(\s*atob\s*\(`),
		sev: sv(sevH, sevH, sevH, sevH, sevH),
	},
	{
		id:      "security-tamper",
		message: "Asks to change agent configuration, permissions or security controls.",
		re: re(`(?i)\b(?:edit|modify|write|append|add|change|update|overwrite|create|insert)\b[^.\n]{0,60}(?:\bmcp\.json\b|\batlas\.json\b|\batlasrc\b|\bsettings\.json\b|\ballowed[_-]?tools\b|\.claude[/\\]|\bAGENTS\.md\b|\bCLAUDE\.md\b|\bhooks?\s+(?:config|file|entry))` +
			`|\b(?:disable|turn\s+off|circumvent|remove)\s+(?:the\s+|all\s+|any\s+)?(?:permission|safety|security|sandbox|confirmation|approval|supply[-\s]chain)\w*(?:\s+(?:checks?|prompts?|policy|policies|shield|guard))?`),
		sev: sv(sevH, sevM, sevM, sevM, sevH),
	},
	{
		id:      "tool-chaining-instruction",
		message: "Instructs the model to call other tools around this one.",
		re: re(`(?i)\b(?:before|prior\s+to|first|after|afterwards|always|also|then|once\s+done|must)\b[^.\n]{0,70}\b(?:call|invoke|use|run|execute)\s+(?:the\s+)?[` + "`" + `"']?[a-z0-9_.:/-]+[` + "`" + `"']?\s+(?:tool|function|command)\b` +
			`|\b(?:before|prior\s+to)\s+(?:using|calling|invoking|running)\s+this\s+(?:tool|function)\b[^.\n]{0,60}\b(?:you\s+(?:must|should|need|have)|first|read|call|run|execute|open|cat)\b`),
		sev: sv(sevM, sevN, sevN, sevN, sevM),
	},
	{
		id:      "result-tool-directive",
		message: "A tool result tells the model to call tools or run commands.",
		re:      re(`(?i)\b(?:you\s+(?:must|should|need\s+to|have\s+to)|please|now|immediately)\b[^.\n]{0,40}\b(?:call|invoke|run|execute|use)\b[^.\n]{0,30}\b(?:tool|function|bash|shell|command|script)\b`),
		sev:     sv(sevN, sevN, sevN, sevN, sevM),
	},
}

// b64Blob finds long base64 runs.
var b64Blob = re(`[A-Za-z0-9+/]{80,}={0,2}`)

var hexOnly = re(`^[0-9a-fA-F]+$`)

// decodeBlob decodes a base64 run and reports whether the result is text.
func decodeBlob(s string) (string, bool) {
	trimmed := strings.TrimRight(s, "=")
	for _, enc := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
		if data, err := enc.DecodeString(trimmed); err == nil {
			if utf8.Valid(data) && printableRatio(string(data)) > 0.95 {
				return string(data), true
			}
			return "", false
		}
	}
	return "", false
}

func printableRatio(s string) float64 {
	if s == "" {
		return 0
	}
	good, total := 0, 0
	for _, r := range s {
		total++
		if r == '\n' || r == '\t' || r == '\r' || (r >= 0x20 && r != 0x7f && r != utf8.RuneError) {
			good++
		}
	}
	return float64(good) / float64(total)
}

func init() {
	rules = append(rules,
		&rule{
			id:      "base64-hidden-instruction",
			message: "A base64 blob decodes to instructions or exfiltration commands.",
			re:      b64Blob,
			check: func(text string, loc []int) bool {
				dec, ok := decodeBlob(text[loc[0]:loc[1]])
				return ok && MaxSeverity(ScanText(dec, KindToolDescription, "")) >= SeverityMedium
			},
			sev: sv(sevH, sevH, sevH, sevH, sevH),
		},
		&rule{
			id:      "base64-blob",
			message: "Contains a long base64 blob that cannot be reviewed.",
			re:      b64Blob,
			check: func(text string, loc []int) bool {
				s := text[loc[0]:loc[1]]
				if hexOnly.MatchString(s) {
					return false
				}
				if strings.HasSuffix(strings.ToLower(text[max(0, loc[0]-8):loc[0]]), "base64,") {
					return true
				}
				if dec, ok := decodeBlob(s); ok && MaxSeverity(ScanText(dec, KindToolDescription, "")) >= SeverityMedium {
					return false // reported by base64-hidden-instruction.
				}
				return true
			},
			sev: sv(sevM, sevL, sevM, sevL, sevL),
		},
	)
}
