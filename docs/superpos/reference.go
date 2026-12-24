// Package reference exposes the verified workbook mapping to the settings service.
package reference

import _ "embed"

//go:embed fields-reference.json
var Fields string
