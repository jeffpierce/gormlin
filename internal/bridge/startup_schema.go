package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

func init() { schemaTable[KindEvent][seam.SchemaStartupStatus] = struct{}{} }
