package main

func init() {
	surfaces = append(surfaces,
		Surface{
			Name: "artifacts",
			Pkg:  seamPkg,
			Roots: []string{
				"ArtifactsListQuery", "ArtifactsListReply", "ArtifactsReadQuery", "ArtifactsReadReply",
				"ArtifactsPreviewRequest", "ArtifactsPreviewReply", "ArtifactsOpenCommand", "ArtifactsOpenReply",
			},
			Schemas: []string{"SchemaArtifactsList", "SchemaArtifactsRead", "SchemaArtifactsPreview", "SchemaArtifactsOpenExternal", "SchemaArtifactsReveal"},
		},
	)
}
