package main

import "fmt"

const (
	pNS = `xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"`
	xml = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`
)

// slideXML is one slide: a title, a body paragraph and a coloured block.
func slideXML(title, body, fill string) []byte {
	return []byte(fmt.Sprintf(`%s<p:sld %s><p:cSld><p:spTree><p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>
<p:sp><p:nvSpPr><p:cNvPr id="2" name="Title"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="500000" y="300000"/><a:ext cx="8000000" cy="900000"/></a:xfrm></p:spPr><p:txBody><a:bodyPr/><a:p><a:r><a:rPr lang="en-US" sz="3600" b="1"/><a:t>%s</a:t></a:r></a:p></p:txBody></p:sp>
<p:sp><p:nvSpPr><p:cNvPr id="3" name="Body"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="500000" y="1400000"/><a:ext cx="5000000" cy="1200000"/></a:xfrm></p:spPr><p:txBody><a:bodyPr/><a:p><a:r><a:rPr lang="en-US" sz="2000"/><a:t>%s</a:t></a:r></a:p></p:txBody></p:sp>
<p:sp><p:nvSpPr><p:cNvPr id="4" name="Block"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="6000000" y="1400000"/><a:ext cx="2400000" cy="2400000"/></a:xfrm><a:prstGeom prst="ellipse"><a:avLst/></a:prstGeom><a:solidFill><a:srgbClr val="%s"/></a:solidFill></p:spPr></p:sp>
</p:spTree></p:cSld></p:sld>`, xml, pNS, title, body, fill))
}

const themeXML = xml + `<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" name="Witness"><a:themeElements>
<a:clrScheme name="W"><a:dk1><a:srgbClr val="000000"/></a:dk1><a:lt1><a:srgbClr val="FFFFFF"/></a:lt1><a:dk2><a:srgbClr val="1F2937"/></a:dk2><a:lt2><a:srgbClr val="F3F4F6"/></a:lt2><a:accent1><a:srgbClr val="2563EB"/></a:accent1><a:accent2><a:srgbClr val="DC2626"/></a:accent2><a:accent3><a:srgbClr val="16A34A"/></a:accent3><a:accent4><a:srgbClr val="D97706"/></a:accent4><a:accent5><a:srgbClr val="7C3AED"/></a:accent5><a:accent6><a:srgbClr val="0891B2"/></a:accent6><a:hlink><a:srgbClr val="2563EB"/></a:hlink><a:folHlink><a:srgbClr val="7C3AED"/></a:folHlink></a:clrScheme>
<a:fontScheme name="W"><a:majorFont><a:latin typeface="Calibri"/><a:ea typeface=""/><a:cs typeface=""/></a:majorFont><a:minorFont><a:latin typeface="Calibri"/><a:ea typeface=""/><a:cs typeface=""/></a:minorFont></a:fontScheme>
<a:fmtScheme name="W"><a:fillStyleLst><a:solidFill><a:schemeClr val="phClr"/></a:solidFill><a:solidFill><a:schemeClr val="phClr"/></a:solidFill><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:fillStyleLst>
<a:lnStyleLst><a:ln w="6350"><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:ln><a:ln w="12700"><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:ln><a:ln w="19050"><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:ln></a:lnStyleLst>
<a:effectStyleLst><a:effectStyle><a:effectLst/></a:effectStyle><a:effectStyle><a:effectLst/></a:effectStyle><a:effectStyle><a:effectLst/></a:effectStyle></a:effectStyleLst>
<a:bgFillStyleLst><a:solidFill><a:schemeClr val="phClr"/></a:solidFill><a:solidFill><a:schemeClr val="phClr"/></a:solidFill><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:bgFillStyleLst></a:fmtScheme></a:themeElements></a:theme>`

func deckPPTX() ([]byte, error) {
	const group = `<p:cSld><p:spTree><p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/></p:spTree></p:cSld>`
	ct := contentTypesHead +
		`<Override PartName="/ppt/presentation.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"/>` +
		`<Override PartName="/ppt/slideMasters/slideMaster1.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.slideMaster+xml"/>` +
		`<Override PartName="/ppt/slideLayouts/slideLayout1.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.slideLayout+xml"/>` +
		`<Override PartName="/ppt/theme/theme1.xml" ContentType="application/vnd.openxmlformats-officedocument.theme+xml"/>`
	files := map[string][]byte{
		"_rels/.rels":                                  []byte(relsHead + `<Relationship Id="rId1" Type="` + officeDoc + `officeDocument" Target="ppt/presentation.xml"/></Relationships>`),
		"ppt/presentation.xml":                         []byte(fmt.Sprintf(`%s<p:presentation %s><p:sldMasterIdLst><p:sldMasterId id="2147483648" r:id="rId1"/></p:sldMasterIdLst><p:sldIdLst><p:sldId id="256" r:id="rId2"/><p:sldId id="257" r:id="rId3"/><p:sldId id="258" r:id="rId4"/></p:sldIdLst><p:sldSz cx="9144000" cy="5143500"/><p:notesSz cx="6858000" cy="9144000"/></p:presentation>`, xml, pNS)),
		"ppt/slideMasters/slideMaster1.xml":            []byte(fmt.Sprintf(`%s<p:sldMaster %s>%s<p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/><p:sldLayoutIdLst><p:sldLayoutId id="2147483649" r:id="rId1"/></p:sldLayoutIdLst></p:sldMaster>`, xml, pNS, group)),
		"ppt/slideMasters/_rels/slideMaster1.xml.rels": []byte(relsHead + `<Relationship Id="rId1" Type="` + officeDoc + `slideLayout" Target="../slideLayouts/slideLayout1.xml"/><Relationship Id="rId2" Type="` + officeDoc + `theme" Target="../theme/theme1.xml"/></Relationships>`),
		"ppt/slideLayouts/slideLayout1.xml":            []byte(fmt.Sprintf(`%s<p:sldLayout %s type="blank">%s</p:sldLayout>`, xml, pNS, group)),
		"ppt/slideLayouts/_rels/slideLayout1.xml.rels": []byte(relsHead + `<Relationship Id="rId1" Type="` + officeDoc + `slideMaster" Target="../slideMasters/slideMaster1.xml"/></Relationships>`),
		"ppt/theme/theme1.xml":                         []byte(themeXML),
	}
	order := []string{"[Content_Types].xml", "_rels/.rels", "ppt/presentation.xml", "ppt/_rels/presentation.xml.rels", "ppt/slideMasters/slideMaster1.xml",
		"ppt/slideMasters/_rels/slideMaster1.xml.rels", "ppt/slideLayouts/slideLayout1.xml", "ppt/slideLayouts/_rels/slideLayout1.xml.rels", "ppt/theme/theme1.xml"}
	prels := relsHead + `<Relationship Id="rId1" Type="` + officeDoc + `slideMaster" Target="slideMasters/slideMaster1.xml"/>`
	for i, s := range []struct{ title, body, fill string }{
		{"Quarterly Review", "Artifacts land in chat, the Artifacts tab and the Board slot.", "2563EB"},
		{"What shipped", "Inline previews for images, PDFs, sheets, slides, audio and video.", "16A34A"},
		{"What is next", "Open every file in its own app from the viewer.", "D97706"},
	} {
		n := i + 1
		name := fmt.Sprintf("ppt/slides/slide%d.xml", n)
		rels := fmt.Sprintf("ppt/slides/_rels/slide%d.xml.rels", n)
		files[name] = slideXML(s.title, s.body, s.fill)
		files[rels] = []byte(relsHead + `<Relationship Id="rId1" Type="` + officeDoc + `slideLayout" Target="../slideLayouts/slideLayout1.xml"/></Relationships>`)
		order = append(order, name, rels)
		ct += fmt.Sprintf(`<Override PartName="/%s" ContentType="application/vnd.openxmlformats-officedocument.presentationml.slide+xml"/>`, name)
		prels += fmt.Sprintf(`<Relationship Id="rId%d" Type="%sslide" Target="slides/slide%d.xml"/>`, n+1, officeDoc, n)
	}
	files["[Content_Types].xml"] = []byte(ct + `</Types>`)
	files["ppt/_rels/presentation.xml.rels"] = []byte(prels + `</Relationships>`)
	return zipFiles(order, files)
}
