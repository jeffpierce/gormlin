package office

import (
	"fmt"
	"strings"
)

func renderPPTTable(b *strings.Builder, frame, table node, z *archive) {
	x, y, width, height := pptGraphicFrameBox(frame)
	grid, rows := table.child("tblGrid").children("gridCol"), table.children("tr")
	if len(rows) == 0 {
		return
	}
	if len(grid) == 0 {
		grid = make([]node, len(rows[0].children("tc")))
	}
	colWidths := make([]float64, len(grid))
	var colTotal float64
	for i, col := range grid {
		colWidths[i] = float64(atoi64(col.attr("w")))
		colTotal += colWidths[i]
	}
	if colTotal <= 0 {
		colTotal = float64(len(grid))
		for i := range colWidths {
			colWidths[i] = 1
		}
	}
	rowHeights := make([]float64, len(rows))
	var rowTotal float64
	for i, row := range rows {
		rowHeights[i] = float64(atoi64(row.attr("h")))
		rowTotal += rowHeights[i]
	}
	if rowTotal <= 0 {
		rowTotal = float64(len(rows))
		for i := range rowHeights {
			rowHeights[i] = 1
		}
	}
	var yOffset float64
	for ri, row := range rows {
		if checkPPTContext(z) {
			return
		}
		rowH := height * rowHeights[ri] / rowTotal
		col := 0
		for _, cell := range row.children("tc") {
			if checkPPTContext(z) {
				return
			}
			if col >= len(colWidths) {
				break
			}
			props := cell.child("tcPr")
			span := atoi(props.attr("gridSpan"))
			if span < 1 {
				span = 1
			}
			if props.attr("hMerge") == "1" || props.attr("vMerge") == "1" {
				col++
				continue
			}
			cellX, cellW := float64(0), float64(0)
			for j := 0; j < col; j++ {
				cellX += width * colWidths[j] / colTotal
			}
			for j := 0; j < span && col+j < len(colWidths); j++ {
				cellW += width * colWidths[col+j] / colTotal
			}
			cellH := rowH
			rowSpan := atoi(props.attr("rowSpan"))
			if rowSpan < 1 {
				rowSpan = 1
			}
			for j := 1; j < rowSpan && ri+j < len(rowHeights); j++ {
				cellH += height * rowHeights[ri+j] / rowTotal
			}
			fill := pptColor(props.child("solidFill"), z)
			if fill == "" {
				fill = "#FFFFFF"
			}
			stroke := pptTableBorder(props, z)
			if stroke == "" {
				stroke = "#777777"
			}
			b.WriteString(fmt.Sprintf("<rect x=\"%.2f\" y=\"%.2f\" width=\"%.2f\" height=\"%.2f\" fill=\"%s\" stroke=\"%s\"/>", px(x+cellX), px(y+yOffset), px(cellW), px(cellH), fill, stroke))
			if tx := cell.child("txBody"); tx.Name != "" {
				renderPPTText(b, node{Name: "sp", Kids: []node{pptTableTextBody(tx)}}, x+cellX, y+yOffset, cellW, cellH, z)
			}
			col += span
		}
		yOffset += rowH
	}
}

func pptTableTextBody(body node) node {
	copy := body
	copy.Kids = append([]node(nil), body.Kids...)
	for i := range copy.Kids {
		if copy.Kids[i].Name != "p" {
			continue
		}
		p := copy.Kids[i]
		p.Kids = append([]node(nil), p.Kids...)
		for j := range p.Kids {
			if p.Kids[j].Name != "r" && p.Kids[j].Name != "fld" {
				continue
			}
			r := p.Kids[j]
			r.Kids = append([]node(nil), r.Kids...)
			rp := r.child("rPr")
			if rp.Name == "" {
				rp = node{Name: "rPr", Attr: map[string]string{"sz": "1350"}}
			} else if rp.attr("sz") == "" {
				rp.Attr = clonePPTAttrs(rp.Attr)
				rp.Attr["sz"] = "1350"
			}
			found := false
			for k := range r.Kids {
				if r.Kids[k].Name == "rPr" {
					r.Kids[k] = rp
					found = true
					break
				}
			}
			if !found {
				r.Kids = append([]node{rp}, r.Kids...)
			}
			p.Kids[j] = r
		}
		copy.Kids[i] = p
	}
	return copy
}

func clonePPTAttrs(in map[string]string) map[string]string {
	out := make(map[string]string, len(in)+1)
	for k, v := range in {
		out[k] = v
	}
	return out
}

func pptGraphicFrameBox(frame node) (x, y, width, height float64) {
	xf := frame.child("xfrm")
	off, ext := xf.child("off"), xf.child("ext")
	if off.Name == "" {
		off, ext = frame.child("off"), frame.child("ext")
	}
	return float64(atoi64(off.attr("x"))), float64(atoi64(off.attr("y"))), float64(atoi64(ext.attr("cx"))), float64(atoi64(ext.attr("cy")))
}

func pptTableBorder(props node, z *archive) string {
	for _, name := range []string{"lnL", "lnR", "lnT", "lnB"} {
		if c := pptColor(props.child(name).child("solidFill"), z); c != "" {
			return c
		}
	}
	return ""
}
