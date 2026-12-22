// Package names holds the patterns of names that more than one package checks.
// The profile parser and the generated-settings validator must accept the same
// values. Otherwise a profile parses and then fails at launch. The patterns in
// schema/profile.schema.json are the same (a test in internal/profile compares
// them).
package names

import "regexp"

var (
	// Model matches a Claude Code model name, alias or provider id of at most
	// 128 characters. It accepts "/" because an Amazon Bedrock ARN has one.
	Model = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]{0,127}$`)
	// Skill matches the name of a standalone skill, at most 256 characters.
	Skill = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,256}$`)
)
