// Package names holds the patterns of names that more than one package checks.
// The profile parser, the generated-settings validator and the launcher must
// accept the same values. Otherwise a profile parses and then fails or loses an
// entry at launch. The patterns in schema/profile.schema.json are the same (a
// test in internal/profile compares them).
//
// Some packages bound a name more tightly for their own input, for example
// orgconfig. Those rules stay in those packages.
package names

import "regexp"

var (
	// Model matches a Claude Code model name, alias or provider id of at most
	// 128 characters. It accepts "/" because an Amazon Bedrock ARN has one.
	Model = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]{0,127}$`)
	// Skill matches the name of a standalone skill, at most 256 characters.
	Skill = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,256}$`)
	// PluginID matches a plugin id, name@marketplace. Each part starts with a
	// letter or a digit, so an id can never read as a command-line flag.
	PluginID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*@[A-Za-z0-9][A-Za-z0-9._-]*$`)
	// Profile matches a profile name.
	Profile = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	// Account matches an account name.
	Account = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	// FullSHA matches a full git commit id in lowercase, SHA-1 or SHA-256.
	FullSHA = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
)
