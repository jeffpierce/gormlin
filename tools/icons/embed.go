package icons

import _ "embed"

// ICO is the approved checked-in Gormlin mark, including PNG representations
// for the small window icon and the larger Windows taskbar/Alt-Tab icon.
//
//go:embed gormlin.ico
var ICO []byte
