// Package scripts hands the installer the shell helpers it needs before there is
// an engine checkout to read them from.
package scripts

import _ "embed"

//go:embed sudo-askpass.sh
var SudoAskpass []byte
