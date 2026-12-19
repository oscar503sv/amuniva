// Package skins defines the palette shared by profile and credit card metadata.
package skins

import "slices"

const Default = "green"

var colors = [...]string{Default, "sage", "moss", "clay", "terracotta", "sand", "ocean", "plum", "charcoal"}

func Colors() []string { return slices.Clone(colors[:]) }

func Valid(color string) bool { return slices.Contains(colors[:], color) }
