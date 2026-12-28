package core

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"
)

type ExportFile struct {
	FileName string `json:"fileName"`
	MimeType string `json:"mimeType"`
	Base64   string `json:"base64"`
}

type ExportBytes struct {
	FileName string
	MimeType string
	Data     []byte
}

type excelNodeItem struct {
	filename string
	config   map[string]any
	port     int
}

type QRCodeResult struct {
	Link  string `json:"link"`
	Image string `json:"image"`
}

type SelectedNodeExportTarget struct {
	VPSAlias string `json:"vpsAlias"`
	FileName string `json:"fileName"`
}

type ExportSelectedNodesRequest struct {
	Nodes []SelectedNodeExportTarget `json:"nodes"`
}

type xlsxImage struct {
	Row  int
	Col  int
	Name string
	Data []byte
	Text string
}

func (s *Service) ExportGroupExcel(alias string, group string) (ExportFile, error) {
	alias = strings.TrimSpace(alias)
	group = strings.TrimSpace(group)
	if alias == "" || group == "" {
		return ExportFile{}, errors.New("VPS 和节点组不能为空")
	}
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return ExportFile{}, err
	}
	targetGroup := resolveTargetGroupName(configs, group)
	items := []excelNodeItem{}
	for filename, config := range configs {
		if !nodeMatchesGroup(config, targetGroup) {
			continue
		}
		items = append(items, excelNodeItem{filename: filename, config: config, port: extractListenPort(config)})
	}
	return s.exportExcelItems(alias, targetGroup, items)
}

func (s *Service) ExportNodeExcel(alias string, filename string, mode string) (ExportFile, error) {
	file, err := s.ExportNodeExcelBytes(alias, filename, mode)
	if err != nil {
		return ExportFile{}, err
	}
	return ExportFile{FileName: file.FileName, MimeType: file.MimeType, Base64: base64.StdEncoding.EncodeToString(file.Data)}, nil
}

func (s *Service) ExportNodeExcelBytes(alias string, filename string, mode string) (ExportBytes, error) {
	alias, exportName, items, err := s.nodeExcelSelection(alias, filename, mode)
	if err != nil {
		return ExportBytes{}, err
	}
	return s.buildExcelItems(alias, exportName, items)
}

func (s *Service) ExportNodeExcelFileName(alias string, filename string, mode string) (string, error) {
	alias, exportName, items, err := s.nodeExcelSelection(alias, filename, mode)
	if err != nil {
		return "", err
	}
	return excelExportFileName(alias, exportName, len(items)), nil
}

func (s *Service) nodeExcelSelection(alias string, filename string, mode string) (string, string, []excelNodeItem, error) {
	alias = strings.TrimSpace(alias)
	filename = strings.TrimSpace(filename)
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "single"
	}
	if alias == "" || filename == "" {
		return "", "", nil, errors.New("VPS 和节点不能为空")
	}
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return "", "", nil, err
	}
	target, ok := configs[filename]
	if !ok {
		return "", "", nil, errors.New("节点不存在")
	}
	items := []excelNodeItem{{filename: filename, config: target, port: extractListenPort(target)}}
	exportName := extractNodeTag(target)
	if mode == "batch" {
		createdAt := metadataCreatedAt(target)
		if createdAt == "" {
			return "", "", nil, errors.New("该节点缺少批次信息，无法批次导出")
		}
		items = []excelNodeItem{}
		for name, config := range configs {
			if metadataCreatedAt(config) != createdAt {
				continue
			}
			items = append(items, excelNodeItem{filename: name, config: config, port: extractListenPort(config)})
		}
		exportName = "批次-" + createdAt
	}
	return alias, exportName, items, nil
}

func (s *Service) exportExcelItems(alias string, exportName string, items []excelNodeItem) (ExportFile, error) {
	file, err := s.buildExcelItems(alias, exportName, items)
	if err != nil {
		return ExportFile{}, err
	}
	return ExportFile{FileName: file.FileName, MimeType: file.MimeType, Base64: base64.StdEncoding.EncodeToString(file.Data)}, nil
}

func (s *Service) buildExcelItems(alias string, exportName string, items []excelNodeItem) (ExportBytes, error) {
	vps, _ := s.getVPS(alias)
	rows := [][]string{{"网络编号", "网络链接", "socks", "二维码", "初次到期日期"}}
	sort.Slice(items, func(i, j int) bool { return items[i].port < items[j].port })
	qrImages := []xlsxImage{}
	for _, item := range items {
		node := parseNode(alias, item.filename, mustJSON(item.config))
		link := nodeShareLink(node, vps)
		socksText := firstSocksOutboundText(item.config)
		if strings.EqualFold(node.Type, "socks") {
			socksText = socksInboundText(node, vps)
			link = ""
		}
		qrText := firstNonEmpty(link, socksText)
		if qrText != "" {
			qrImages = append(qrImages, xlsxImage{Row: len(rows), Col: 3, Name: fmt.Sprintf("qr%d.png", len(qrImages)+1), Text: qrText})
		}
		rows = append(rows, []string{
			extractNodeTag(item.config),
			link,
			socksText,
			"扫码",
			calculateExpireDate(extractNodeTag(item.config), metadataCreatedAt(item.config)),
		})
	}
	if len(rows) == 1 {
		return ExportBytes{}, errors.New("未找到可导出的节点数据")
	}
	data, err := buildSimpleXLSX(rows, qrImages)
	if err != nil {
		return ExportBytes{}, err
	}
	fileName := excelExportFileName(alias, exportName, len(rows)-1)
	return ExportBytes{FileName: fileName, MimeType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", Data: data}, nil
}

func excelExportFileName(alias string, exportName string, count int) string {
	return safeFileName(fmt.Sprintf("%s_%s_%d个.xlsx", alias, exportName, count))
}

func (s *Service) ExportSelectedNodesExcelBytes(req ExportSelectedNodesRequest) (ExportBytes, error) {
	if len(req.Nodes) == 0 {
		return ExportBytes{}, errors.New("请选择需要导出的节点")
	}

	byVPS := make(map[string][]string)
	aliasOrder := []string{}
	for _, target := range req.Nodes {
		alias := strings.TrimSpace(target.VPSAlias)
		fn := strings.TrimSpace(target.FileName)
		if alias == "" || fn == "" {
			continue
		}
		if _, ok := byVPS[alias]; !ok {
			aliasOrder = append(aliasOrder, alias)
		}
		byVPS[alias] = append(byVPS[alias], fn)
	}
	if len(byVPS) == 0 {
		return ExportBytes{}, errors.New("未找到有效的节点选择")
	}

	type selectedItem struct {
		alias    string
		filename string
		config   map[string]any
		port     int
	}
	var allItems []selectedItem

	for _, alias := range aliasOrder {
		fileNames := byVPS[alias]
		configs, err := s.loadNodeConfigMap(alias)
		if err != nil {
			continue
		}
		for _, fn := range fileNames {
			if cfg, ok := configs[fn]; ok {
				allItems = append(allItems, selectedItem{
					alias:    alias,
					filename: fn,
					config:   cfg,
					port:     extractListenPort(cfg),
				})
			}
		}
	}

	if len(allItems) == 0 {
		return ExportBytes{}, errors.New("所选节点配置不存在或已被删除")
	}

	sort.SliceStable(allItems, func(i, j int) bool {
		if allItems[i].alias != allItems[j].alias {
			return allItems[i].alias < allItems[j].alias
		}
		return allItems[i].port < allItems[j].port
	})

	rows := [][]string{{"网络编号", "网络链接", "socks", "二维码", "初次到期日期"}}
	qrImages := []xlsxImage{}

	for _, item := range allItems {
		vps, _ := s.getVPS(item.alias)
		node := parseNode(item.alias, item.filename, mustJSON(item.config))
		link := nodeShareLink(node, vps)
		socksText := firstSocksOutboundText(item.config)
		if strings.EqualFold(node.Type, "socks") {
			socksText = socksInboundText(node, vps)
			link = ""
		}
		qrText := firstNonEmpty(link, socksText)
		if qrText != "" {
			qrImages = append(qrImages, xlsxImage{Row: len(rows), Col: 3, Name: fmt.Sprintf("qr%d.png", len(qrImages)+1), Text: qrText})
		}
		tag := extractNodeTag(item.config)
		rows = append(rows, []string{
			tag,
			link,
			socksText,
			"扫码",
			calculateExpireDate(tag, metadataCreatedAt(item.config)),
		})
	}

	if len(rows) == 1 {
		return ExportBytes{}, errors.New("未找到可导出的节点数据")
	}

	data, err := buildSimpleXLSX(rows, qrImages)
	if err != nil {
		return ExportBytes{}, err
	}

	exportName := "批量勾选节点"
	if len(aliasOrder) == 1 {
		exportName = fmt.Sprintf("%s_批量勾选", aliasOrder[0])
	}
	fileName := safeFileName(fmt.Sprintf("%s_%d个.xlsx", exportName, len(allItems)))
	return ExportBytes{
		FileName: fileName,
		MimeType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		Data:     data,
	}, nil
}

func (s *Service) ExportSelectedNodesExcel(req ExportSelectedNodesRequest) (ExportFile, error) {
	file, err := s.ExportSelectedNodesExcelBytes(req)
	if err != nil {
		return ExportFile{}, err
	}
	return ExportFile{
		FileName: file.FileName,
		MimeType: file.MimeType,
		Base64:   base64.StdEncoding.EncodeToString(file.Data),
	}, nil
}

func (s *Service) GetNodeQRCode(alias string, filename string) (QRCodeResult, error) {
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return QRCodeResult{}, err
	}
	config, ok := configs[filename]
	if !ok {
		return QRCodeResult{}, errors.New("节点不存在")
	}
	vps, _ := s.getVPS(alias)
	node := parseNode(alias, filename, mustJSON(config))
	link := nodeShareLink(node, vps)
	if link == "" {
		return QRCodeResult{}, errors.New("节点链接生成失败")
	}
	png, err := qrcode.Encode(link, qrcode.Medium, 240)
	if err != nil {
		return QRCodeResult{}, err
	}
	return QRCodeResult{Link: link, Image: "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)}, nil
}

func nodeShareLink(node NodeSummary, vps VPS) string {
	host := nodePublicHost(node, vps)
	if host == "" || node.ListenPort <= 0 {
		return ""
	}
	tag := url.QueryEscape(firstNonEmpty(node.Tag, node.FileName))
	protocol := strings.ToLower(firstNonEmpty(node.Type, "vless"))
	switch protocol {
	case "anytls":
		values := url.Values{}
		values.Set("security", "tls")
		values.Set("sni", firstNonEmpty(node.ServerName, "bing.com"))
		values.Set("insecure", "1")
		values.Set("allowInsecure", "1")
		return fmt.Sprintf("anytls://%s@%s:%d?%s#%s", node.UUID, host, node.ListenPort, values.Encode(), tag)
	case "trojan":
		values := url.Values{}
		values.Set("security", "tls")
		values.Set("sni", firstNonEmpty(node.ServerName, host))
		values.Set("insecure", "1")
		values.Set("allowInsecure", "1")
		return fmt.Sprintf("trojan://%s@%s:%d?%s#%s", node.UUID, host, node.ListenPort, values.Encode(), tag)
	case "vmess":
		payload := map[string]string{
			"v":    "2",
			"ps":   firstNonEmpty(node.Tag, node.FileName),
			"add":  host,
			"port": strconv.Itoa(node.ListenPort),
			"id":   node.UUID,
			"aid":  "0",
			"net":  "tcp",
			"type": "none",
			"host": "",
			"path": "",
			"tls":  "",
		}
		data, _ := json.Marshal(payload)
		return "vmess://" + base64.StdEncoding.EncodeToString(data)
	case "socks":
		return socksInboundText(node, vps)
	case "vless":
		if node.Reality {
			values := url.Values{}
			values.Set("encryption", "none")
			values.Set("security", "reality")
			values.Set("sni", firstNonEmpty(node.ServerName, "stock.adobe.com"))
			values.Set("fp", firstNonEmpty(node.Fingerprint, "firefox"))
			values.Set("pbk", node.PublicKey)
			values.Set("sid", node.ShortID)
			values.Set("type", "tcp")
			if node.Flow != "" {
				values.Set("flow", node.Flow)
			}
			return fmt.Sprintf("vless://%s@%s:%d?%s#%s", node.UUID, host, node.ListenPort, values.Encode(), tag)
		}
		values := url.Values{}
		values.Set("encryption", "none")
		values.Set("security", "tls")
		values.Set("sni", firstNonEmpty(node.ServerName, host))
		values.Set("type", "tcp")
		values.Set("insecure", "1")
		values.Set("allowInsecure", "1")
		return fmt.Sprintf("vless://%s@%s:%d?%s#%s", node.UUID, host, node.ListenPort, values.Encode(), tag)
	default:
		return fmt.Sprintf("vless://%s@%s:%d#%s", node.UUID, host, node.ListenPort, tag)
	}
}

func socksInboundText(node NodeSummary, vps VPS) string {
	host := nodePublicHost(node, vps)
	if host == "" || node.ListenPort <= 0 {
		return ""
	}
	return strings.Join([]string{
		host,
		strconv.Itoa(node.ListenPort),
		node.Username,
		node.Password,
	}, ":")
}

func nodePublicHost(node NodeSummary, vps VPS) string {
	host := strings.TrimSpace(node.Host)
	if host == "" || host == "::" || host == "0.0.0.0" {
		host = strings.TrimSpace(vps.Domain)
		if host == "" {
			host = strings.TrimSpace(vps.Address)
		}
	}
	return host
}

func firstSocksOutboundText(config map[string]any) string {
	outbounds, _ := config["outbounds"].([]any)
	for _, raw := range outbounds {
		outbound, ok := raw.(map[string]any)
		if !ok || strings.ToLower(asString(outbound["type"])) != "socks" {
			continue
		}
		return strings.Join([]string{
			asString(outbound["server"]),
			asString(outbound["server_port"]),
			asString(outbound["username"]),
			asString(outbound["password"]),
		}, ":")
	}
	return ""
}

func calculateExpireDate(tag string, createdAt string) string {
	return calculateExpireDateAt(tag, createdAt, time.Now())
}

func calculateExpireDateAt(tag string, createdAt string, now time.Time) string {
	base := now
	if created, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(createdAt)); err == nil {
		base = created.In(now.Location())
	}
	match := regexp.MustCompile(`^(\d{1,2})\.(\d{1,2})(?:[-_]|$)`).FindStringSubmatch(strings.TrimSpace(tag))
	if !isPlainIPTag(tag) && len(match) == 3 {
		month := asInt(match[1])
		day := asInt(match[2])
		if parsed := time.Date(base.Year(), time.Month(month), day, 0, 0, 0, 0, base.Location()); parsed.Month() == time.Month(month) && parsed.Day() == day {
			base = parsed
		}
	}
	return base.AddDate(0, 0, 30).Format("2006-01-02")
}

func buildSimpleXLSX(rows [][]string, images []xlsxImage) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	hasImages := len(images) > 0
	files := map[string]string{
		"[Content_Types].xml":        contentTypesXML(hasImages),
		"_rels/.rels":                `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/workbook.xml":            `<?xml version="1.0" encoding="UTF-8"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="节点" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/worksheets/sheet1.xml":   simpleSheetXML(rows, hasImages),
	}
	if hasImages {
		files["xl/worksheets/_rels/sheet1.xml.rels"] = `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/></Relationships>`
		files["xl/drawings/drawing1.xml"] = drawingXML(images)
		files["xl/drawings/_rels/drawing1.xml.rels"] = drawingRelsXML(images)
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write([]byte(files[name])); err != nil {
			return nil, err
		}
	}
	for _, img := range images {
		if img.Name == "" {
			continue
		}
		data := img.Data
		if len(data) == 0 && strings.TrimSpace(img.Text) != "" {
			png, err := qrcode.Encode(img.Text, qrcode.Low, 140)
			if err != nil {
				return nil, err
			}
			data = png
		}
		if len(data) == 0 {
			continue
		}
		w, err := zw.Create("xl/media/" + img.Name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func contentTypesXML(hasImages bool) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/>`)
	if hasImages {
		b.WriteString(`<Default Extension="png" ContentType="image/png"/><Override PartName="/xl/drawings/drawing1.xml" ContentType="application/vnd.openxmlformats-officedocument.drawing+xml"/>`)
	}
	b.WriteString(`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`)
	return b.String()
}

func simpleSheetXML(rows [][]string, hasDrawing bool) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">`)
	if maxRowColumns(rows) >= 7 {
		b.WriteString(`<cols><col min="1" max="1" width="18" customWidth="1"/><col min="2" max="3" width="72" customWidth="1"/><col min="4" max="4" width="34" customWidth="1"/><col min="5" max="6" width="18" customWidth="1"/><col min="7" max="7" width="16" customWidth="1"/></cols><sheetData>`)
	} else {
		b.WriteString(`<cols><col min="1" max="1" width="18" customWidth="1"/><col min="2" max="2" width="72" customWidth="1"/><col min="3" max="3" width="34" customWidth="1"/><col min="4" max="4" width="18" customWidth="1"/><col min="5" max="5" width="16" customWidth="1"/></cols><sheetData>`)
	}
	for r, row := range rows {
		if r == 0 {
			b.WriteString(fmt.Sprintf(`<row r="%d">`, r+1))
		} else {
			b.WriteString(fmt.Sprintf(`<row r="%d" ht="95" customHeight="1">`, r+1))
		}
		for c, value := range row {
			cell := fmt.Sprintf("%s%d", excelColumnName(c), r+1)
			b.WriteString(fmt.Sprintf(`<c r="%s" t="inlineStr"><is><t>%s</t></is></c>`, cell, html.EscapeString(sanitizeXMLText(value))))
		}
		b.WriteString(`</row>`)
	}
	b.WriteString(`</sheetData>`)
	if hasDrawing {
		b.WriteString(`<drawing r:id="rId1"/>`)
	}
	b.WriteString(`</worksheet>`)
	return b.String()
}

func excelColumnName(index int) string {
	if index < 0 {
		return "A"
	}
	var parts []byte
	for n := index; n >= 0; n = n/26 - 1 {
		parts = append(parts, byte('A'+n%26))
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return string(parts)
}

func sanitizeXMLText(value string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return r
		case r >= 0x20 && r <= 0xD7FF:
			return r
		case r >= 0xE000 && r <= 0xFFFD:
			return r
		case r >= 0x10000 && r <= 0x10FFFF:
			return r
		default:
			return -1
		}
	}, value)
}

func maxRowColumns(rows [][]string) int {
	maxCols := 0
	for _, row := range rows {
		if len(row) > maxCols {
			maxCols = len(row)
		}
	}
	return maxCols
}

func drawingXML(images []xlsxImage) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><xdr:wsDr xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">`)
	for i, img := range images {
		id := i + 1
		b.WriteString(fmt.Sprintf(`<xdr:oneCellAnchor><xdr:from><xdr:col>%d</xdr:col><xdr:colOff>90000</xdr:colOff><xdr:row>%d</xdr:row><xdr:rowOff>90000</xdr:rowOff></xdr:from><xdr:ext cx="1000000" cy="1000000"/><xdr:pic><xdr:nvPicPr><xdr:cNvPr id="%d" name="二维码%d"/><xdr:cNvPicPr/></xdr:nvPicPr><xdr:blipFill><a:blip r:embed="rId%d"/><a:stretch><a:fillRect/></a:stretch></xdr:blipFill><xdr:spPr><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></xdr:spPr></xdr:pic><xdr:clientData/></xdr:oneCellAnchor>`, img.Col, img.Row, id, id, id))
	}
	b.WriteString(`</xdr:wsDr>`)
	return b.String()
}

func drawingRelsXML(images []xlsxImage) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for i, img := range images {
		b.WriteString(fmt.Sprintf(`<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="../media/%s"/>`, i+1, html.EscapeString(img.Name)))
	}
	b.WriteString(`</Relationships>`)
	return b.String()
}
