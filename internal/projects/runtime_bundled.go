//go:build darwin && projectruntime

package projects

import _ "embed"

//go:embed runtime.tar.gz
var runtimeArchive string

//go:embed runtime-notices.txt
var runtimeNotices string
