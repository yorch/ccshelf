package doctor

import (
	"bytes"
	"fmt"
	"io"
	"sort"

	"github.com/yorch/ccshelf/internal/catalog"
)

// Areas of the setup check, in the order of the report.
const (
	AreaClaude   = "claude"
	AreaConfig   = "config"
	AreaAccounts = "accounts"
	AreaSources  = "sources"
	AreaProfiles = "profiles"
	AreaPlugins  = "plugins"
	AreaPolicy   = "policy"
	AreaUpdate   = "update"
)

// Codes of the setup check.
const (
	SetupNoClaude       = "DOC101"
	SetupClaudeVersion  = "DOC102"
	SetupPluginList     = "DOC103"
	SetupMarketList     = "DOC104"
	SetupConfig         = "DOC105"
	SetupNoConfig       = "DOC106"
	SetupAccountDir     = "DOC107"
	SetupAccount        = "DOC108"
	SetupSourceFailed   = "DOC109"
	SetupSourceNoCache  = "DOC110"
	SetupOrgConfig      = "DOC111"
	SetupProfileInvalid = "DOC112"
	SetupNeedsTrust     = "DOC113"
	SetupTrustChanged   = "DOC114"
	SetupTrustRecord    = "DOC115"
	SetupProjectFolder  = "DOC116"
	SetupNoProfiles     = "DOC117"
	SetupNotInstalled   = "DOC118"
	SetupNoMarketplace  = "DOC119"
	SetupUpdate         = "DOC120"
	SetupPolicyNotKnown = "DOC121"
	SetupSkillName      = "DOC122"
	SetupProtectLess    = "DOC123"
)

// setupRule is one kind of finding of the setup check.
type setupRule struct {
	Rule
	area string
}

var setupRules = []setupRule{
	{Rule{SetupNoClaude, "claude-binary", Error, "No usable claude binary was found, or it does not start."}, AreaClaude},
	{Rule{SetupClaudeVersion, "claude-version", Warning, "The version of claude could not be read."}, AreaClaude},
	{Rule{SetupPluginList, "plugin-list", Error, "claude could not list the installed plugins, so a run stops."}, AreaPlugins},
	{Rule{SetupMarketList, "marketplace-list", Warning, "claude could not list the added marketplaces."}, AreaPlugins},
	{Rule{SetupConfig, "config", Error, "The configuration file cannot be read or is not valid."}, AreaConfig},
	{Rule{SetupNoConfig, "no-config", Info, "There is no configuration file. ccshelf uses the defaults."}, AreaConfig},
	{Rule{SetupAccountDir, "account-dir", Warning, "The directory of an account does not exist."}, AreaAccounts},
	{Rule{SetupAccount, "account", Error, "A run of a profile cannot use the account that the profile selects."}, AreaAccounts},
	{Rule{SetupSourceFailed, "source", Warning, "A profile source cannot be used."}, AreaSources},
	{Rule{SetupSourceNoCache, "source-not-cached", Warning, "The commit that a git source needs is not in the cache."}, AreaSources},
	{Rule{SetupOrgConfig, "org-config", Error, "The ccshelf.toml of a source is not valid, so every run stops."}, AreaSources},
	{Rule{SetupProfileInvalid, "profile", Error, "A profile does not resolve. It is a warning for a shared profile that the user never trusted."}, AreaProfiles},
	{Rule{SetupNeedsTrust, "needs-trust", Info, "Shared profiles that the user did not review yet."}, AreaProfiles},
	{Rule{SetupTrustChanged, "trust-changed", Warning, "A profile changed after the user trusted it."}, AreaProfiles},
	{Rule{SetupTrustRecord, "trust-record", Error, "The trust records cannot be read, or a closure is not consistent."}, AreaProfiles},
	{Rule{SetupProjectFolder, "project-folder", Info, "The .ccshelf folder of the project is not loaded."}, AreaProfiles},
	{Rule{SetupNoProfiles, "no-profiles", Info, "There are no profiles."}, AreaProfiles},
	{Rule{SetupNotInstalled, "plugin-missing", Warning, "A profile that the user can run includes plugins that are not installed."}, AreaPlugins},
	{Rule{SetupNoMarketplace, "marketplace-missing", Warning, "A profile that the user can run needs a marketplace that is not added."}, AreaPlugins},
	{Rule{SetupUpdate, "update", Info, "A newer version of ccshelf is available, as an earlier check recorded."}, AreaUpdate},
	{Rule{SetupPolicyNotKnown, "policy-detection", Error, "The managed policy could not be read, so a run stops."}, AreaPolicy},
	{Rule{SetupSkillName, "skill-name", Warning, "A profile that the user can run names a skill that is not found, and a skill with a similar name exists."}, AreaProfiles},
	{Rule{SetupProtectLess, "protection-reduced", Warning, "A git source protects less than when ccshelf read it before, or the record of that cannot be read."}, AreaSources},
}

func setupRuleOf(code string) (setupRule, bool) {
	for _, r := range setupRules {
		if r.Code == code {
			return r, true
		}
	}
	return setupRule{}, false
}

// SetupRules returns the rules of the setup check, ordered by code.
func SetupRules() []Rule {
	out := make([]Rule, 0, len(setupRules))
	for _, r := range setupRules {
		out = append(out, r.Rule)
	}
	return out
}

// Area states. AreaSkipped is an area that was not checked.
const (
	AreaOK      = "ok"
	AreaWarn    = "warn"
	AreaError   = "error"
	AreaSkipped = "skipped"
)

// Area is one line of the summary of the setup check.
type Area struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

// SetupSource is what the setup check knows about one configured source.
type SetupSource struct {
	// Number is the position in the configuration, from 1.
	Number int    `json:"number"`
	Type   string `json:"type"`
	// Location is the path, the repository URL or the plugin id.
	Location string `json:"location"`
	// Follows is "tag v1.2.0", "branch main" or "commit <sha>" for a git source.
	Follows string `json:"follows,omitempty"`
	Commit  string `json:"commit,omitempty"`
	// Unconfirmed is true when nothing on this machine says that the ref names
	// this commit: no profile is trusted at the ref.
	Unconfirmed bool `json:"unconfirmed,omitempty"`
	// FetchedAt is when the commit was fetched, and CheckedAt is when the
	// remote was last asked for the head of the branch. Both are RFC 3339.
	FetchedAt string `json:"fetched_at,omitempty"`
	CheckedAt string `json:"checked_at,omitempty"`
	// State is "ok", "not-cached" or "unavailable".
	State string `json:"state"`
}

// SetupProfile is what the setup check knows about one profile.
type SetupProfile struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Source string `json:"source"`
	// State is "ready", "needs-trust", "changed", "project-untrusted",
	// "unknown" (the trust records cannot be read) or "invalid".
	State string `json:"state"`
	// RunRefused is true when managed policy makes "ccshelf run" exit 3.
	RunRefused bool   `json:"run_refused"`
	Error      string `json:"error,omitempty"`
}

// SetupReport is the result of the check of this machine's setup.
type SetupReport struct {
	Report
	Areas    []Area
	Sources  []SetupSource
	Profiles []SetupProfile
}

// Add appends a finding. It fills the check name and the severity of the rule
// of f.Code when they are empty.
func (r *SetupReport) Add(f Finding) {
	if rule, ok := setupRuleOf(f.Code); ok {
		if f.Check == "" {
			f.Check = rule.Check
		}
		if f.Severity == "" {
			f.Severity = rule.Severity
		}
	}
	r.Findings = append(r.Findings, f)
}

// Skip records a part of the check that did not run.
func (r *SetupReport) Skip(code, reason string) {
	rule, _ := setupRuleOf(code)
	r.Skipped = append(r.Skipped, Skip{Code: code, Check: rule.Check, Reason: reason})
}

// SetArea adds a summary line. Finish sets the state, unless skipped is true.
func (r *SetupReport) SetArea(name, detail string, skipped bool) {
	a := Area{Name: name, Detail: detail}
	if skipped {
		a.Status = AreaSkipped
	}
	r.Areas = append(r.Areas, a)
}

// Finish makes the text safe to show, sorts the findings and sets the state of
// each area from its worst finding.
func (r *SetupReport) Finish() {
	worst := map[string]string{}
	for i := range r.Findings {
		f := &r.Findings[i]
		f.Message, f.Hint = catalog.Text(f.Message, 600), catalog.Text(f.Hint, 1000)
		area := AreaPolicy // the POL codes
		if rule, ok := setupRuleOf(f.Code); ok {
			area = rule.area
		}
		switch f.Severity {
		case Error:
			worst[area] = AreaError
		case Warning:
			if worst[area] == "" {
				worst[area] = AreaWarn
			}
		}
	}
	sortFindings(r.Findings)
	for i := range r.Skipped {
		r.Skipped[i].Reason = catalog.Text(r.Skipped[i].Reason, 600)
	}
	for i := range r.Areas {
		a := &r.Areas[i]
		a.Detail = catalog.Text(a.Detail, 600)
		if w := worst[a.Name]; w != "" {
			a.Status = w
		} else if a.Status == "" {
			a.Status = AreaOK
		}
	}
	for i := range r.Sources {
		r.Sources[i].Location = catalog.Text(r.Sources[i].Location, 500)
		r.Sources[i].Follows = catalog.Text(r.Sources[i].Follows, 300)
	}
	for i := range r.Profiles {
		p := &r.Profiles[i]
		p.Name, p.Source, p.Error = catalog.Text(p.Name, 128), catalog.Text(p.Source, 500), catalog.Text(p.Error, 600)
	}
	sort.SliceStable(r.Profiles, func(i, j int) bool { return r.Profiles[i].Name < r.Profiles[j].Name })
}

// WriteText writes the summary of the areas and then the report.
func (r *SetupReport) WriteText(w io.Writer) error {
	var b bytes.Buffer
	for _, a := range r.Areas {
		fmt.Fprintf(&b, "%-7s  %-8s  %s\n", a.Status, a.Name, oneLine(a.Detail))
	}
	b.WriteByte('\n')
	if _, err := w.Write(b.Bytes()); err != nil {
		return err
	}
	return r.Report.WriteText(w)
}
