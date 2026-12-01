package office

import (
	"encoding/base64"
	"fmt"
	"path"
	"strings"
)

func renderPPTLayers(b *strings.Builder, slideRoot node, z *archive, slideRels map[string]relationship, slide string, w, h float64, notes *[]string) {
	layout, layoutRels := relatedPart(z, slideRels, slide, "slideLayout")
	master, masterRels := relatedPart(z, layoutRels, layout, "slideMaster")
	if master != "" {
		themePart, _ := relatedPart(z, masterRels, master, "theme")
		pptThemePart(z, z.entries[themePart])
		if masterRoot, err := parsePPTPart(z, master); err == nil {
			z.colorMap = map[string]string{"tx1": "dk1", "tx2": "dk2", "bg1": "lt1", "bg2": "lt2"}
			if cm := masterRoot.child("clrMap"); cm.Name != "" {
				for key, value := range cm.Attr {
					z.colorMap[key] = value
				}
			}
		}
	} else if z.theme == nil {
		z.theme = pptTheme(z)
		z.colorMap = map[string]string{"tx1": "dk1", "tx2": "dk2", "bg1": "lt1", "bg2": "lt2"}
	}
	bg, bgPart := firstBackground(slideRoot, slide, layout, master, z)
	bgRels, _ := relationshipsFor(z, bgPart)
	b.WriteString(svgBackground(bg, w, h, z, bgRels, bgPart, notes))
	slideTree := pptShapeTree(slideRoot)
	used := map[string]bool{}
	var masterShapes []node
	if master != "" {
		renderPartShapes(b, z.entries[master], z, nil, master, nil, nil, used, notes, false)
		if root, err := parsePPTPart(z, master); err == nil {
			masterShapes = pptShapeTree(root).Kids
		}
	}
	if layout != "" {
		layoutRels, _ := relationshipsFor(z, layout)
		renderPartShapes(b, z.entries[layout], z, layoutRels, layout, slideTree.Kids, masterShapes, used, notes, true)
	}
	for _, n := range slideTree.Kids {
		if checkPPTContext(z) {
			return
		}
		if z.outputErr != nil {
			return
		}
		if placeholderKey(n) != "" {
			if inherited, ok := pptLayoutPlaceholder(z, layout, master, n); ok {
				renderPPTElement(b, inherited, z, layoutRels, layout, notes)
				continue
			}
		}
		renderPPTElement(b, n, z, slideRels, slide, notes)
	}
}

func relatedPart(z *archive, rels map[string]relationship, base, suffix string) (string, map[string]relationship) {
	for _, rel := range rels {
		if rel.Mode == "External" || !strings.Contains(rel.Type, suffix) {
			continue
		}
		part := resolvePart(base, rel.Target)
		if part == "" || len(z.entries[part]) == 0 {
			continue
		}
		next, _ := relationshipsFor(z, part)
		return part, next
	}
	return "", nil
}

func relationshipsFor(z *archive, part string) (map[string]relationship, error) {
	name := path.Join(path.Dir(part), "_rels", path.Base(part)+".rels")
	if data := z.entries[name]; len(data) > 0 {
		return parseRelationships(data)
	}
	return nil, nil
}

func renderPartShapes(b *strings.Builder, data []byte, z *archive, rels map[string]relationship, part string, slideShapes, masterShapes []node, used map[string]bool, notes *[]string, allowPlaceholder bool) {
	root, err := parsePPTPart(z, part)
	if err != nil {
		return
	}
	for _, n := range pptShapeTree(root).Kids {
		if checkPPTContext(z) {
			return
		}
		if z.outputErr != nil {
			return
		}
		key := placeholderKey(n)
		if key != "" {
			if !allowPlaceholder {
				continue
			}
			if slide := matchingPlaceholder(slideShapes, key); slide != nil {
				// Render this merged placeholder at its slide-tree position to preserve z-order.
				continue
			} else {
				continue
			}
		}
		renderPPTElement(b, n, z, rels, part, notes)
	}
}

func pptLayoutPlaceholder(z *archive, layoutPart, masterPart string, slide node) (node, bool) {
	if layoutPart == "" || len(z.entries[layoutPart]) == 0 {
		return node{}, false
	}
	layoutRoot, err := parsePPTPart(z, layoutPart)
	if err != nil {
		return node{}, false
	}
	layoutShape := matchingPlaceholder(pptShapeTree(layoutRoot).Kids, placeholderKey(slide))
	if layoutShape == nil {
		return node{}, false
	}
	// Parsed parts are cached and shared by every slide: merge into clones only.
	merged := cloneNode(*layoutShape)
	styleKey := placeholderKey(slide)
	if masterPart != "" {
		if masterRoot, e := parsePPTPart(z, masterPart); e == nil {
			if masterShape := matchingPlaceholder(pptShapeTree(masterRoot).Kids, placeholderKey(slide)); masterShape != nil {
				merged = inheritMasterPlaceholder(merged, cloneNode(*masterShape))
				if key := placeholderKey(*masterShape); key != "" {
					styleKey = key
				}
			}
		}
	}
	merged = withTextBody(merged, slide.child("txBody"))
	if masterPart != "" {
		if masterRoot, e := parsePPTPart(z, masterPart); e == nil {
			merged = inheritMasterTxStyle(merged, masterRoot.child("txStyles"), styleKey)
		}
	}
	merged = withSlideGeometry(merged, slide)
	return merged, true
}

func renderPPTElement(b *strings.Builder, n node, z *archive, rels map[string]relationship, part string, notes *[]string) {
	switch n.Name {
	case "sp", "cxnSp":
		if len(findNodes(n, "videoFile")) > 0 {
			renderPPTPlaceholder(b, n, "Video", notes)
			return
		}
		if len(findNodes(n, "model3D")) > 0 {
			renderPPTPlaceholder(b, n, "3D model", notes)
			return
		}
		renderPPTShape(b, n, z, notes)
	case "pic":
		renderPPTPicture(b, n, z, rels, part, notes)
	case "graphicFrame":
		if table := n.child("graphic").child("graphicData").child("tbl"); table.Name != "" {
			renderPPTTable(b, n, table, z)
			return
		}
		label := "Chart"
		uri := n.child("graphic").child("graphicData").attr("uri")
		if strings.Contains(uri, "diagram") {
			label = "SmartArt"
		} else if strings.Contains(uri, "model3d") {
			label = "3D model"
		} else if strings.Contains(uri, "video") {
			label = "Video"
		}
		renderPPTPlaceholder(b, n, label, notes)
	case "grpSp":
		xf := n.child("grpSpPr").child("xfrm")
		off, ext := xf.child("off"), xf.child("ext")
		chOff, chExt := xf.child("chOff"), xf.child("chExt")
		cx, cy := atoi64(chExt.attr("cx")), atoi64(chExt.attr("cy"))
		valid := cx > 0 && cy > 0 && atoi64(ext.attr("cx")) > 0 && atoi64(ext.attr("cy")) > 0
		if xf.attr("rot") != "" {
			unsupported(notes, "group rotation approximated")
		}
		if !valid {
			unsupported(notes, "group transform missing child extent")
		} else {
			b.WriteString(fmt.Sprintf("<g transform=\"translate(%.2f %.2f) scale(%g %g) translate(%.2f %.2f)\">", px(float64(atoi64(off.attr("x")))), px(float64(atoi64(off.attr("y")))), float64(atoi64(ext.attr("cx")))/float64(cx), float64(atoi64(ext.attr("cy")))/float64(cy), -px(float64(atoi64(chOff.attr("x")))), -px(float64(atoi64(chOff.attr("y"))))))
		}
		if !valid {
			b.WriteString("<g>")
		}
		for _, child := range n.Kids {
			if checkPPTContext(z) {
				break
			}
			if z.outputErr != nil {
				break
			}
			renderPPTElement(b, child, z, rels, part, notes)
		}
		b.WriteString("</g>")
	}
}

func placeholderKey(n node) string {
	ph := n.child("nvSpPr").child("nvPr").child("ph")
	if ph.Name == "" {
		return ""
	}
	return ph.attr("type") + "/" + ph.attr("idx")
}

func matchingPlaceholder(nodes []node, key string) *node {
	parts := strings.SplitN(key, "/", 2)
	wantType, wantIdx := parts[0], ""
	if len(parts) == 2 {
		wantIdx = parts[1]
	}
	for i := range nodes {
		got := strings.SplitN(placeholderKey(nodes[i]), "/", 2)
		gotType, gotIdx := got[0], ""
		if len(got) == 2 {
			gotIdx = got[1]
		}
		if gotIdx == wantIdx && (gotType == wantType || wantType == "") {
			return &nodes[i]
		}
	}
	return nil
}

func firstBackground(slide node, slidePart, layout, master string, z *archive) (node, string) {
	if bg := slide.child("cSld").child("bg"); bg.Name != "" {
		return bg, slidePart
	}
	for _, part := range []string{layout, master} {
		if raw := z.entries[part]; len(raw) > 0 {
			if root, err := readNode(raw); err == nil {
				if bg := root.child("cSld").child("bg"); bg.Name != "" {
					return bg, part
				}
			}
		}
	}
	return node{}, ""
}

func svgBackground(bg node, w, h float64, z *archive, rels map[string]relationship, part string, notes *[]string) string {
	fill := "white"
	props := bg.child("bgPr")
	if c := pptColor(props.child("solidFill"), z); c != "" {
		fill = c
	}
	if grad := props.child("gradFill").child("gsLst"); len(grad.Kids) > 0 {
		unsupported(notes, "slide background gradient direction approximated")
		var b strings.Builder
		b.WriteString("<defs><linearGradient id=\"officeBackground\" x1=\"0\" y1=\"0\" x2=\"100%\" y2=\"0\">")
		for _, stop := range grad.Kids {
			color := pptColor(stop, z)
			if color == "" {
				continue
			}
			pos := atoi64(stop.attr("pos"))
			if pos < 0 || pos > 100000 {
				pos = 0
			}
			b.WriteString(fmt.Sprintf("<stop offset=\"%g%%\" stop-color=\"%s\"/>", float64(pos)/1000, color))
		}
		b.WriteString("</linearGradient></defs>")
		return b.String() + fmt.Sprintf("<rect width=\"%.2f\" height=\"%.2f\" fill=\"url(#officeBackground)\"/>", px(w), px(h))
	}
	if blip := props.child("blipFill").child("blip"); blip.Name != "" {
		if rel, ok := rels[blip.attr("embed")]; ok && rel.Mode != "External" {
			image := resolvePart(part, rel.Target)
			if data := z.entries[image]; len(data) > 0 {
				encodedLen := base64.StdEncoding.EncodedLen(len(data))
				if z.outputBytes+encodedLen+1024 > maxOutputBytes {
					z.outputErr = previewError(ErrOutputLimit, fmt.Errorf("slide background image exceeds rendered output limit"))
					return ""
				}
				return fmt.Sprintf("<image x=\"0\" y=\"0\" width=\"%.2f\" height=\"%.2f\" preserveAspectRatio=\"none\" href=\"data:%s;base64,%s\"/>", px(w), px(h), imageMedia(image), base64.StdEncoding.EncodeToString(data))
			}
		}
		unsupported(notes, "unresolved slide background image")
	}
	return fmt.Sprintf("<rect width=\"%.2f\" height=\"%.2f\" fill=\"%s\"/>", px(w), px(h), fill)
}
