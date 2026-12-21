package core

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/skip2/go-qrcode"
	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

type MiddleAccelerationExcelRequest struct {
	RelayURL      string `json:"relayUrl"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	EntryID       string `json:"entryId"`
	MiddleDomain  string `json:"middleDomain"`
	FileName      string `json:"fileName"`
	FilePath      string `json:"filePath,omitempty"`
	FileBase64    string `json:"fileBase64,omitempty"`
	MaxRetry      int    `json:"maxRetry"`
	Concurrency   int    `json:"concurrency"`
	ReuseExisting bool   `json:"reuseExisting"`
}

type MiddleInputFilePreview struct {
	Cancelled   bool   `json:"cancelled"`
	IsTable     bool   `json:"isTable"`
	FileName    string `json:"fileName"`
	FilePath    string `json:"filePath"`
	LinkCount   int    `json:"linkCount"`
	PreviewText string `json:"previewText"`
	TextContent string `json:"textContent"`
}

type MiddleAccelerationExcelResult struct {
	Success bool       `json:"success"`
	Message string     `json:"message"`
	Logs    []string   `json:"logs"`
	Output  string     `json:"output"`
	File    ExportFile `json:"file"`
}

type MiddleAccelerationExcelBytesResult struct {
	Success bool
	Message string
	Logs    []string
	Output  string
	File    ExportBytes
}

type MiddleAccelerationExcelSavedResult struct {
	Success       bool       `json:"success"`
	Message       string     `json:"message"`
	Logs          []string   `json:"logs"`
	Output        string     `json:"output"`
	FilePath      string     `json:"filePath"`
	FileName      string     `json:"fileName"`
	HasCachedFile bool       `json:"hasCachedFile"`
	File          ExportFile `json:"file,omitempty"`
}

func InspectMiddleInputFile(filePath string) (MiddleInputFilePreview, error) {
	cleanPath := strings.TrimSpace(filePath)
	if cleanPath == "" {
		return MiddleInputFilePreview{Cancelled: true}, nil
	}
	info, err := os.Stat(cleanPath)
	if err != nil {
		return MiddleInputFilePreview{}, fmt.Errorf("无法读取所选文件：%w", err)
	}
	if info.IsDir() {
		return MiddleInputFilePreview{}, errors.New("所选路径是文件夹，请选择具体文件")
	}
	if info.Size() > 32<<20 {
		return MiddleInputFilePreview{}, errors.New("文件超过 32MB 大小限制")
	}
	data, err := os.ReadFile(cleanPath)
	if err != nil {
		return MiddleInputFilePreview{}, fmt.Errorf("读取文件失败：%w", err)
	}
	fileName := filepath.Base(cleanPath)

	if bytes.HasPrefix(data, []byte("PK\x03\x04")) || strings.EqualFold(filepath.Ext(fileName), ".xlsx") {
		rows, err := readXLSXRows(data)
		if err != nil {
			return MiddleInputFilePreview{}, err
		}
		if len(rows) < 2 {
			return MiddleInputFilePreview{}, errors.New("Excel 没有可处理的数据行")
		}
		linkCol, err := findNodeLinkColumn(rows, nil)
		if err != nil {
			return MiddleInputFilePreview{}, err
		}
		linkCount := 0
		for i := 1; i < len(rows); i++ {
			link := strings.TrimSpace(cellAt(rows[i], linkCol))
			if link == "" {
				continue
			}
			if _, parseErr := parseMiddleNodeLink(link); parseErr == nil {
				linkCount++
			}
		}
		if linkCount == 0 {
			return MiddleInputFilePreview{}, errors.New("Excel 的节点链接列未找到有效协议链接")
		}
		colTitle := strings.TrimSpace(cellAt(rows[0], linkCol))
		if colTitle == "" {
			colTitle = fmt.Sprintf("第 %d 列", linkCol+1)
		}
		return MiddleInputFilePreview{
			IsTable:   true,
			FileName:  fileName,
			FilePath:  cleanPath,
			LinkCount: linkCount,
			PreviewText: fmt.Sprintf(
				"已上传表格：%s（共识别到 %d 条有效节点，来源列：%s）\n点击“生成”后会自动读取直连节点，生成“中转加速节点”与“中转加速二维码”并导出文件。",
				fileName, linkCount, colTitle,
			),
		}, nil
	}

	if bytes.HasPrefix(data, []byte{0xD0, 0xCF, 0x11, 0xE0}) {
		return MiddleInputFilePreview{}, errors.New("暂不支持旧版二进制 BIFF .xls，请在 Excel 或 WPS 中另存为 .xlsx 或网页表格 .xls/.html 后重试")
	}

	normalized := normalizeTableTextBytes(data)
	if isHTMLTableData(normalized) {
		doc, err := nethtml.Parse(bytes.NewReader(normalized))
		if err != nil {
			return MiddleInputFilePreview{}, fmt.Errorf("网页表格解析失败：%w", err)
		}
		tableNode := findBestHTMLTable(doc)
		if tableNode == nil {
			return MiddleInputFilePreview{}, errors.New("表格文件中未找到有效的 <table> 数据")
		}
		trNodes := collectHTMLTableRows(tableNode)
		if len(trNodes) < 2 {
			return MiddleInputFilePreview{}, errors.New("表格没有可处理的数据行")
		}
		if len(trNodes) > maxExcelRows {
			return MiddleInputFilePreview{}, fmt.Errorf("表格行数超过 %d 行上限", maxExcelRows)
		}
		allRows := make([][]string, len(trNodes))
		for i, tr := range trNodes {
			cells := collectHTMLRowCells(tr)
			if len(cells) > maxExcelColumns {
				return MiddleInputFilePreview{}, fmt.Errorf("表格列数超过 %d 列上限", maxExcelColumns)
			}
			rowText := make([]string, len(cells))
			for j, cell := range cells {
				rowText[j] = strings.TrimSpace(extractHTMLNodeText(cell))
			}
			allRows[i] = rowText
		}
		headerRowIdx := 0
		if len(allRows[0]) <= 1 && len(allRows) >= 3 && len(allRows[1]) >= 2 {
			headerRowIdx = 1
		}
		tableRows := allRows[headerRowIdx:]
		linkCol, err := findNodeLinkColumn(tableRows, nil)
		if err != nil {
			return MiddleInputFilePreview{}, err
		}
		linkCount := 0
		for offset := 1; offset < len(tableRows); offset++ {
			rawLink := strings.TrimSpace(cellAt(tableRows[offset], linkCol))
			if rawLink == "" {
				continue
			}
			if _, parseErr := parseMiddleNodeLink(rawLink); parseErr == nil {
				linkCount++
			}
		}
		if linkCount == 0 {
			return MiddleInputFilePreview{}, errors.New("普通直连节点列未找到有效协议链接")
		}
		colTitle := strings.TrimSpace(cellAt(tableRows[0], linkCol))
		if colTitle == "" {
			colTitle = fmt.Sprintf("第 %d 列", linkCol+1)
		}
		return MiddleInputFilePreview{
			IsTable:   true,
			FileName:  fileName,
			FilePath:  cleanPath,
			LinkCount: linkCount,
			PreviewText: fmt.Sprintf(
				"已上传表格：%s（共识别到 %d 条有效节点，来源列：%s）\n点击“生成”后会自动读取直连节点，生成“中转加速节点”与“中转加速二维码”并导出文件。",
				fileName, linkCount, colTitle,
			),
		}, nil
	}

	return MiddleInputFilePreview{
		IsTable:     false,
		FileName:    fileName,
		FilePath:    cleanPath,
		TextContent: string(normalized),
	}, nil
}

func (s *Service) RunMiddleAccelerationExcel(req MiddleAccelerationExcelRequest, emit func(string)) (MiddleAccelerationExcelResult, error) {
	fileResult, err := s.RunMiddleAccelerationExcelBytes(req, emit)
	if err != nil {
		return MiddleAccelerationExcelResult{Logs: fileResult.Logs}, err
	}
	return MiddleAccelerationExcelResult{
		Success: fileResult.Success,
		Message: fileResult.Message,
		Logs:    fileResult.Logs,
		Output:  fileResult.Output,
		File: ExportFile{
			FileName: fileResult.File.FileName,
			MimeType: fileResult.File.MimeType,
			Base64:   base64.StdEncoding.EncodeToString(fileResult.File.Data),
		},
	}, nil
}

func (s *Service) RunMiddleAccelerationExcelBytes(req MiddleAccelerationExcelRequest, emit func(string)) (MiddleAccelerationExcelBytesResult, error) {
	result := MiddleAccelerationExcelBytesResult{Logs: []string{}}
	logf := func(line string) {
		result.Logs = append(result.Logs, line)
		if emit != nil {
			emit(line)
		}
	}
	var data []byte
	var err error
	if strings.TrimSpace(req.FileBase64) != "" {
		data, err = base64.StdEncoding.DecodeString(req.FileBase64)
		if err != nil {
			return result, errors.New("表格文件解码失败")
		}
	} else if cleanPath := strings.TrimSpace(req.FilePath); cleanPath != "" {
		info, statErr := os.Stat(cleanPath)
		if statErr != nil {
			return result, fmt.Errorf("无法读取表格文件：%w", statErr)
		}
		if info.IsDir() {
			return result, errors.New("所选路径是文件夹，请选择表格文件")
		}
		if info.Size() > 32<<20 {
			return result, errors.New("表格文件超过 32MB 大小限制")
		}
		data, err = os.ReadFile(cleanPath)
		if err != nil {
			return result, fmt.Errorf("读取表格文件失败：%w", err)
		}
		if strings.TrimSpace(req.FileName) == "" {
			req.FileName = filepath.Base(cleanPath)
		}
	} else {
		return result, errors.New("请先上传表格文件")
	}
	if int64(len(data)) > 32<<20 {
		return result, errors.New("表格文件超过 32MB 大小限制")
	}
	if !bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		normalized := normalizeTableTextBytes(data)
		if isHTMLTableData(normalized) {
			return s.runMiddleAccelerationHTMLTableBytes(normalized, req, emit, result, logf)
		}
		if bytes.HasPrefix(data, []byte{0xD0, 0xCF, 0x11, 0xE0}) {
			return result, errors.New("暂不支持旧版二进制 BIFF .xls，请在 Excel 或 WPS 中另存为 .xlsx 或网页表格 .xls/.html 后重试")
		}
	}
	rows, err := readXLSXRows(data)
	if err != nil {
		return result, err
	}
	if len(rows) < 2 {
		return result, errors.New("Excel 没有可处理的数据")
	}
	linkCol, err := findNodeLinkColumn(rows, logf)
	if err != nil {
		return result, err
	}
	links := make([]string, 0, len(rows)-1)
	rowIndexes := make([]int, 0, len(rows)-1)
	for i := 1; i < len(rows); i++ {
		link := strings.TrimSpace(cellAt(rows[i], linkCol))
		if link == "" {
			continue
		}
		if _, parseErr := parseMiddleNodeLink(link); parseErr != nil {
			logf(fmt.Sprintf("第 %d 行跳过（非有效节点链接）：%v", i+1, parseErr))
			continue
		}
		links = append(links, link)
		rowIndexes = append(rowIndexes, i)
	}
	if len(links) == 0 {
		return result, errors.New("Excel 的节点链接列未找到有效协议链接")
	}
	logf(fmt.Sprintf("Excel 读取完成：%d 条节点链接", len(links)))

	middle, err := s.RunMiddleAccelerationWithLogger(MiddleAccelerationRequest{
		RelayURL:      req.RelayURL,
		Username:      req.Username,
		Password:      req.Password,
		EntryID:       req.EntryID,
		MiddleDomain:  req.MiddleDomain,
		InputText:     strings.Join(links, "\n"),
		MaxRetry:      req.MaxRetry,
		Concurrency:   req.Concurrency,
		ReuseExisting: req.ReuseExisting,
	}, emit)
	if err != nil {
		return result, err
	}
	result.Logs = append(result.Logs, middle.Logs...)
	result.Output = middle.Output
	if len(middle.Items) != len(links) {
		return result, errors.New("中转结果数量与 Excel 链接数量不一致")
	}

	middleByRow := map[int]string{}
	for i, rowIndex := range rowIndexes {
		if middle.Items[i].Success {
			middleByRow[rowIndex] = middle.Items[i].Output
		}
	}
	outputRows, images := buildMiddleExcelRows(rows, linkCol, middleByRow)
	fileData, err := buildSimpleXLSX(outputRows, images)
	if err != nil {
		return result, err
	}
	name := strings.TrimSuffix(req.FileName, filepath.Ext(req.FileName))
	if name == "" {
		name = "中转结果"
	}
	result.File = ExportBytes{
		FileName: safeFileName("中转-" + name + ".xlsx"),
		MimeType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		Data:     fileData,
	}
	successCount := 0
	for _, item := range middle.Items {
		if item.Success {
			successCount++
		}
	}
	result.Success = successCount == len(links)
	result.Message = fmt.Sprintf("Excel 中转完成：成功 %d 条，失败 %d 条", successCount, len(links)-successCount)
	logf(result.Message)
	return result, nil
}

func readXLSXRows(data []byte) ([][]string, error) {
	if int64(len(data)) > 32<<20 {
		return nil, errors.New("Excel 文件超过 32MB 大小限制")
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("Excel 文件格式无效")
	}
	shared := []string{}
	if text, ok := zipText(zr, "xl/sharedStrings.xml"); ok {
		shared = parseSharedStrings(text)
	}
	sheet, ok := zipText(zr, "xl/worksheets/sheet1.xml")
	if !ok {
		return nil, errors.New("Excel 未找到第一个工作表")
	}
	rows, err := parseSheetRows(sheet, shared)
	if err != nil {
		return nil, err
	}
	return rows, nil
}

const (
	maxExcelEntryBytes = 16 << 20
	maxExcelRows       = 20000
	maxExcelColumns    = 256
)

func zipText(zr *zip.Reader, name string) (string, bool) {
	for _, file := range zr.File {
		if file.Name != name {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			return "", false
		}
		data, readErr := io.ReadAll(io.LimitReader(rc, maxExcelEntryBytes+1))
		_ = rc.Close()
		if readErr != nil || int64(len(data)) > maxExcelEntryBytes {
			return "", false
		}
		return string(data), true
	}
	return "", false
}

func parseSharedStrings(text string) []string {
	type textNode struct {
		Text string `xml:",chardata"`
	}
	type richText struct {
		Text textNode `xml:"t"`
	}
	type sharedItem struct {
		Text string     `xml:"t"`
		Runs []richText `xml:"r"`
	}
	type sharedStrings struct {
		Items []sharedItem `xml:"si"`
	}
	var doc sharedStrings
	if err := xml.Unmarshal([]byte(text), &doc); err != nil {
		return nil
	}
	values := make([]string, 0, len(doc.Items))
	for _, item := range doc.Items {
		if item.Text != "" {
			values = append(values, item.Text)
			continue
		}
		var parts []string
		for _, run := range item.Runs {
			parts = append(parts, run.Text.Text)
		}
		values = append(values, strings.Join(parts, ""))
	}
	return values
}

func parseSheetRows(text string, shared []string) ([][]string, error) {
	decoder := xml.NewDecoder(strings.NewReader(text))
	rows := [][]string{}
	currentRow := -1
	for {
		token, err := decoder.Token()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return nil, err
			}
			break
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "c" {
			continue
		}
		ref := attrValue(start.Attr, "r")
		cellType := attrValue(start.Attr, "t")
		col, row := cellRef(ref)
		if row <= 0 {
			if currentRow < 0 {
				row = 1
			} else {
				row = currentRow + 1
			}
		}
		if row > maxExcelRows {
			return nil, fmt.Errorf("Excel 行数超过 %d 行上限", maxExcelRows)
		}
		for len(rows) < row {
			rows = append(rows, []string{})
		}
		if row-1 > currentRow {
			currentRow = row - 1
		}
		if col < 0 {
			col = len(rows[row-1])
		}
		if col >= maxExcelColumns {
			return nil, fmt.Errorf("Excel 列数超过 %d 列上限", maxExcelColumns)
		}
		value := readCellValue(decoder, cellType, shared)
		for len(rows[row-1]) <= col {
			rows[row-1] = append(rows[row-1], "")
		}
		rows[row-1][col] = value
	}
	return rows, nil
}

func readCellValue(decoder *xml.Decoder, cellType string, shared []string) string {
	var value string
	for {
		token, err := decoder.Token()
		if err != nil {
			return value
		}
		switch t := token.(type) {
		case xml.StartElement:
			if t.Name.Local == "v" || t.Name.Local == "t" {
				var text string
				_ = decoder.DecodeElement(&text, &t)
				value = text
			}
		case xml.EndElement:
			if t.Name.Local == "c" {
				if cellType == "s" {
					index, _ := strconv.Atoi(value)
					if index >= 0 && index < len(shared) {
						return shared[index]
					}
				}
				return html.UnescapeString(value)
			}
		}
	}
}

func attrValue(attrs []xml.Attr, name string) string {
	for _, attr := range attrs {
		if attr.Name.Local == name {
			return attr.Value
		}
	}
	return ""
}

func cellRef(ref string) (int, int) {
	col := 0
	rowText := ""
	for _, r := range ref {
		if r >= 'A' && r <= 'Z' {
			col = col*26 + int(r-'A'+1)
			continue
		}
		if r >= 'a' && r <= 'z' {
			col = col*26 + int(r-'a'+1)
			continue
		}
		if r >= '0' && r <= '9' {
			rowText += string(r)
		}
	}
	row, _ := strconv.Atoi(rowText)
	return col - 1, row
}

func isExcludedSourceHeader(val string) bool {
	clean := strings.ToLower(strings.TrimSpace(val))
	if clean == "" {
		return false
	}
	for _, kw := range []string{"中转", "二维码", "qrcode", "qr"} {
		if strings.Contains(clean, kw) {
			return true
		}
	}
	return false
}

func findNodeLinkColumn(rows [][]string, logf func(string)) (int, error) {
	if len(rows) == 0 {
		return -1, errors.New("表格内容为空")
	}
	header := rows[0]
	// 1. 优先精确识别“普通直连节点 / 直连节点 / 网络链接 / 节点链接”等列，且排除中转与二维码列
	primaryKeywords := []string{
		"普通直连节点", "直连节点", "直连链接", "原始节点", "原始链接", "原节点",
		"网络链接", "节点链接", "协议链接",
	}
	secondaryKeywords := []string{
		"节点", "链接", "代理链接", "节点地址", "网络地址", "代理",
		"url", "link", "proxy", "node", "address",
	}
	for _, group := range [][]string{primaryKeywords, secondaryKeywords} {
		for _, kw := range group {
			for col, val := range header {
				if isExcludedSourceHeader(val) {
					continue
				}
				cleanVal := strings.ToLower(strings.TrimSpace(val))
				if cleanVal == kw || strings.Contains(cleanVal, kw) {
					if logf != nil {
						logf(fmt.Sprintf("识别到节点链接列：第 %d 列（表头：%q）", col+1, strings.TrimSpace(val)))
					}
					return col, nil
				}
			}
		}
	}

	// 2. 表头未命中，基于前若干行数据内容嗅探（优先带协议头 :// 的直连节点链接）
	maxCols := 0
	for _, row := range rows {
		if len(row) > maxCols {
			maxCols = len(row)
		}
	}
	checkRows := len(rows)
	if checkRows > 20 {
		checkRows = 20
	}
	bestCol := -1
	bestScore := 0
	for col := 0; col < maxCols; col++ {
		if isExcludedSourceHeader(cellAt(header, col)) {
			continue
		}
		score := 0
		for r := 1; r < checkRows; r++ {
			val := strings.TrimSpace(cellAt(rows[r], col))
			if val == "" {
				continue
			}
			if _, err := parseMiddleNodeLink(val); err == nil {
				if strings.Contains(val, "://") {
					score += 3
				} else {
					score += 2
				}
			}
		}
		if score > bestScore {
			bestScore = score
			bestCol = col
		}
	}
	if bestCol >= 0 && bestScore >= 1 {
		colName := cellAt(header, bestCol)
		if logf != nil {
			logf(fmt.Sprintf("内容嗅探识别节点链接列：第 %d 列（表头：%q）", bestCol+1, colName))
		}
		return bestCol, nil
	}

	return -1, errors.New("未找到节点链接列，请确认包含“普通直连节点”、“网络链接”、“节点链接”等表头或包含有效协议链接")
}

func findMiddleNodeColumn(header []string) int {
	keywords := []string{"中转加速节点", "中转节点", "中转加速链接", "中转链接", "中转地址", "加速节点", "加速链接"}
	for _, kw := range keywords {
		for col, val := range header {
			clean := strings.ToLower(strings.TrimSpace(val))
			if strings.Contains(clean, "二维码") || strings.Contains(clean, "qr") {
				continue
			}
			if clean == kw || strings.Contains(clean, kw) {
				return col
			}
		}
	}
	return -1
}

func findDirectQRColumn(header []string) int {
	keywords := []string{"普通直连二维码", "直连二维码", "二维码", "qrcode"}
	for _, kw := range keywords {
		for col, val := range header {
			clean := strings.ToLower(strings.TrimSpace(val))
			if strings.Contains(clean, "中转") || strings.Contains(clean, "加速") {
				continue
			}
			if clean == kw || strings.Contains(clean, kw) {
				return col
			}
		}
	}
	return -1
}

func findMiddleQRColumn(header []string) int {
	keywords := []string{"中转加速二维码", "中转二维码", "加速二维码"}
	for _, kw := range keywords {
		for col, val := range header {
			clean := strings.ToLower(strings.TrimSpace(val))
			if clean == kw || strings.Contains(clean, kw) {
				return col
			}
		}
	}
	return -1
}

func findColumn(header []string, name string) int {
	for i, value := range header {
		if strings.TrimSpace(value) == name {
			return i
		}
	}
	return -1
}

func cellAt(row []string, col int) string {
	if col < 0 || col >= len(row) {
		return ""
	}
	return row[col]
}

func buildMiddleExcelRows(inputRows [][]string, linkCol int, middleByRow map[int]string) ([][]string, []xlsxImage) {
	header := append([]string{}, inputRows[0]...)
	middleCol := findMiddleNodeColumn(header)
	insertMiddleCol := middleCol < 0
	qrCol := findDirectQRColumn(header)
	middleQRCol := findMiddleQRColumn(header)
	insertMiddleQRCol := middleQRCol < 0

	if insertMiddleCol {
		middleCol = linkCol + 1
		header = insertStringAt(header, middleCol, "中转链接")
		if qrCol >= middleCol {
			qrCol++
		}
		if middleQRCol >= middleCol {
			middleQRCol++
		}
	}
	if insertMiddleQRCol {
		if qrCol >= 0 {
			middleQRCol = qrCol + 1
			header = insertStringAt(header, middleQRCol, "中转二维码")
		} else {
			middleQRCol = len(header)
			header = append(header, "中转二维码")
		}
	}

	outputRows := [][]string{header}
	images := []xlsxImage{}
	for i := 1; i < len(inputRows); i++ {
		row := append([]string{}, inputRows[i]...)
		link := strings.TrimSpace(cellAt(inputRows[i], linkCol))
		middleLink := middleByRow[i]
		if insertMiddleCol {
			row = insertStringAt(row, middleCol, middleLink)
		}
		if insertMiddleQRCol {
			qrLabel := ""
			if middleLink != "" {
				qrLabel = "扫码"
			}
			if qrCol >= 0 {
				row = insertStringAt(row, middleQRCol, qrLabel)
			} else {
				row = append(row, qrLabel)
			}
		}
		for len(row) < len(header) {
			row = append(row, "")
		}
		if !insertMiddleCol && middleLink != "" {
			row[middleCol] = middleLink
		}
		if qrCol >= 0 && link != "" {
			if _, err := parseMiddleNodeLink(link); err == nil {
				row[qrCol] = "扫码"
				images = append(images, xlsxImage{Row: len(outputRows), Col: qrCol, Name: fmt.Sprintf("qr%d.png", len(images)+1), Text: link})
			}
		}
		if middleLink != "" {
			row[middleQRCol] = "扫码"
			images = append(images, xlsxImage{Row: len(outputRows), Col: middleQRCol, Name: fmt.Sprintf("qr%d.png", len(images)+1), Text: middleLink})
		}
		outputRows = append(outputRows, row)
	}
	return outputRows, images
}

func normalizeTableTextBytes(data []byte) []byte {
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		return data[3:]
	}
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE {
		u16 := make([]uint16, 0, (len(data)-2)/2)
		for i := 2; i+1 < len(data); i += 2 {
			u16 = append(u16, binary.LittleEndian.Uint16(data[i:i+2]))
		}
		return []byte(string(utf16.Decode(u16)))
	}
	if len(data) >= 2 && data[0] == 0xFE && data[1] == 0xFF {
		u16 := make([]uint16, 0, (len(data)-2)/2)
		for i := 2; i+1 < len(data); i += 2 {
			u16 = append(u16, binary.BigEndian.Uint16(data[i:i+2]))
		}
		return []byte(string(utf16.Decode(u16)))
	}
	return data
}

func isHTMLTableData(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	lower := strings.ToLower(string(data))
	return strings.Contains(lower, "<table") && (strings.Contains(lower, "<tr") || strings.Contains(lower, "<td") || strings.Contains(lower, "<th"))
}

func (s *Service) runMiddleAccelerationHTMLTableBytes(
	data []byte,
	req MiddleAccelerationExcelRequest,
	emit func(string),
	result MiddleAccelerationExcelBytesResult,
	logf func(string),
) (MiddleAccelerationExcelBytesResult, error) {
	doc, err := nethtml.Parse(bytes.NewReader(data))
	if err != nil {
		return result, fmt.Errorf("网页表格解析失败：%w", err)
	}
	tableNode := findBestHTMLTable(doc)
	if tableNode == nil {
		return result, errors.New("表格文件中未找到有效的 <table> 数据")
	}
	trNodes := collectHTMLTableRows(tableNode)
	if len(trNodes) < 2 {
		return result, errors.New("表格没有可处理的数据行")
	}
	if len(trNodes) > maxExcelRows {
		return result, fmt.Errorf("表格行数超过 %d 行上限", maxExcelRows)
	}

	allRows := make([][]string, len(trNodes))
	for i, tr := range trNodes {
		cells := collectHTMLRowCells(tr)
		if len(cells) > maxExcelColumns {
			return result, fmt.Errorf("表格列数超过 %d 列上限", maxExcelColumns)
		}
		rowText := make([]string, len(cells))
		for j, cell := range cells {
			rowText[j] = strings.TrimSpace(extractHTMLNodeText(cell))
		}
		allRows[i] = rowText
	}

	headerRowIdx := 0
	if len(allRows[0]) <= 1 && len(allRows) >= 3 && len(allRows[1]) >= 2 {
		headerRowIdx = 1
	}
	tableRows := allRows[headerRowIdx:]
	linkCol, err := findNodeLinkColumn(tableRows, logf)
	if err != nil {
		return result, err
	}

	links := make([]string, 0, len(tableRows)-1)
	trIndexes := make([]int, 0, len(tableRows)-1)
	for offset := 1; offset < len(tableRows); offset++ {
		rawLink := strings.TrimSpace(cellAt(tableRows[offset], linkCol))
		if rawLink == "" {
			continue
		}
		if _, parseErr := parseMiddleNodeLink(rawLink); parseErr != nil {
			logf(fmt.Sprintf("第 %d 行跳过（非有效节点链接）：%v", headerRowIdx+offset+1, parseErr))
			continue
		}
		links = append(links, rawLink)
		trIndexes = append(trIndexes, headerRowIdx+offset)
	}
	if len(links) == 0 {
		return result, errors.New("普通直连节点列未找到有效协议链接")
	}
	logf(fmt.Sprintf("表格读取完成：%d 条直连节点链接", len(links)))

	middle, err := s.RunMiddleAccelerationWithLogger(MiddleAccelerationRequest{
		RelayURL:      req.RelayURL,
		Username:      req.Username,
		Password:      req.Password,
		EntryID:       req.EntryID,
		MiddleDomain:  req.MiddleDomain,
		InputText:     strings.Join(links, "\n"),
		MaxRetry:      req.MaxRetry,
		Concurrency:   req.Concurrency,
		ReuseExisting: req.ReuseExisting,
	}, emit)
	if err != nil {
		return result, err
	}
	result.Logs = append(result.Logs, middle.Logs...)
	result.Output = middle.Output
	if len(middle.Items) != len(links) {
		return result, errors.New("中转结果数量与表格链接数量不一致")
	}

	middleByTR := make(map[int]string, len(trIndexes))
	for i, trIdx := range trIndexes {
		if middle.Items[i].Success && strings.TrimSpace(middle.Items[i].Output) != "" {
			middleByTR[trIdx] = middle.Items[i].Output
		}
	}

	header := append([]string{}, allRows[headerRowIdx]...)
	middleCol := findMiddleNodeColumn(header)
	directQRCol := findDirectQRColumn(header)
	middleQRCol := findMiddleQRColumn(header)

	if middleCol < 0 {
		middleCol = linkCol + 1
		insertHTMLTableColumn(trNodes, headerRowIdx, middleCol, "中转加速节点", "width: 260px; min-width: 260px;", false)
		header = insertStringAt(header, middleCol, "中转加速节点")
		if directQRCol >= middleCol {
			directQRCol++
		}
		if middleQRCol >= middleCol {
			middleQRCol++
		}
	} else {
		logf(fmt.Sprintf("回填目标列：第 %d 列（%q）", middleCol+1, strings.TrimSpace(header[middleCol])))
	}

	if middleQRCol < 0 {
		if directQRCol >= 0 {
			middleQRCol = directQRCol + 1
		} else {
			middleQRCol = len(header)
		}
		insertHTMLTableColumn(trNodes, headerRowIdx, middleQRCol, "中转加速二维码", "width: 136px; min-width: 136px;", true)
		header = insertStringAt(header, middleQRCol, "中转加速二维码")
	} else {
		logf(fmt.Sprintf("回填二维码列：第 %d 列（%q）", middleQRCol+1, strings.TrimSpace(header[middleQRCol])))
	}

	for trIdx := headerRowIdx + 1; trIdx < len(trNodes); trIdx++ {
		middleLink := middleByTR[trIdx]
		if middleLink == "" {
			continue
		}
		cells := ensureHTMLRowCellCount(trNodes[trIdx], maxInt(middleCol, middleQRCol)+1)
		var linkCell, directQRCell *nethtml.Node
		if linkCol >= 0 && linkCol < len(cells) {
			linkCell = cells[linkCol]
		}
		if directQRCol >= 0 && directQRCol < len(cells) {
			directQRCell = cells[directQRCol]
		}
		updateHTMLMiddleLinkCell(cells[middleCol], linkCell, middleLink)
		if err := updateHTMLMiddleQRCell(cells[middleQRCol], directQRCell, middleLink); err != nil {
			return result, fmt.Errorf("生成中转二维码失败：%w", err)
		}
	}

	var outBuf bytes.Buffer
	if err := nethtml.Render(&outBuf, doc); err != nil {
		return result, fmt.Errorf("生成中转表格失败：%w", err)
	}

	origExt := strings.ToLower(filepath.Ext(strings.TrimSpace(req.FileName)))
	outExt := ".xls"
	mimeType := "application/vnd.ms-excel"
	if origExt == ".html" || origExt == ".htm" {
		outExt = origExt
		mimeType = "text/html; charset=utf-8"
	}
	baseName := strings.TrimSuffix(strings.TrimSpace(req.FileName), filepath.Ext(strings.TrimSpace(req.FileName)))
	if baseName == "" {
		baseName = "中转结果"
	}
	result.File = ExportBytes{
		FileName: safeFileName("中转-" + baseName + outExt),
		MimeType: mimeType,
		Data:     outBuf.Bytes(),
	}

	successCount := 0
	for _, item := range middle.Items {
		if item.Success {
			successCount++
		}
	}
	result.Success = successCount == len(links)
	result.Message = fmt.Sprintf("表格中转完成：成功 %d 条，失败 %d 条", successCount, len(links)-successCount)
	logf(result.Message)
	return result, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func findBestHTMLTable(root *nethtml.Node) *nethtml.Node {
	var best *nethtml.Node
	bestRows := 0
	var walk func(*nethtml.Node)
	walk = func(n *nethtml.Node) {
		if n == nil {
			return
		}
		if n.Type == nethtml.ElementNode && n.DataAtom == atom.Table {
			rows := collectHTMLTableRows(n)
			if len(rows) >= 2 && best == nil {
				best = n
				bestRows = len(rows)
				return
			}
			if len(rows) > bestRows {
				best = n
				bestRows = len(rows)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return best
}

func collectHTMLTableRows(table *nethtml.Node) []*nethtml.Node {
	var rows []*nethtml.Node
	var walk func(*nethtml.Node)
	walk = func(n *nethtml.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != nethtml.ElementNode {
				continue
			}
			if c.DataAtom == atom.Table {
				continue
			}
			if c.DataAtom == atom.Tr {
				rows = append(rows, c)
				continue
			}
			walk(c)
		}
	}
	walk(table)
	return rows
}

func collectHTMLRowCells(tr *nethtml.Node) []*nethtml.Node {
	var cells []*nethtml.Node
	for c := tr.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == nethtml.ElementNode && (c.DataAtom == atom.Td || c.DataAtom == atom.Th) {
			cells = append(cells, c)
		}
	}
	return cells
}

func extractHTMLNodeText(n *nethtml.Node) string {
	var b strings.Builder
	var walk func(*nethtml.Node)
	walk = func(cur *nethtml.Node) {
		if cur == nil {
			return
		}
		if cur.Type == nethtml.TextNode {
			b.WriteString(cur.Data)
			return
		}
		if cur.Type == nethtml.ElementNode && cur.DataAtom == atom.Br {
			b.WriteByte('\n')
			return
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func getHTMLAttr(n *nethtml.Node, key string) string {
	if n == nil {
		return ""
	}
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func setHTMLAttr(n *nethtml.Node, key, val string) {
	if n == nil {
		return
	}
	for i := range n.Attr {
		if strings.EqualFold(n.Attr[i].Key, key) {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, nethtml.Attribute{Key: key, Val: val})
}

func removeHTMLAttr(n *nethtml.Node, key string) {
	if n == nil {
		return
	}
	kept := n.Attr[:0]
	for _, a := range n.Attr {
		if !strings.EqualFold(a.Key, key) {
			kept = append(kept, a)
		}
	}
	n.Attr = kept
}

func clearHTMLChildren(n *nethtml.Node) {
	if n == nil {
		return
	}
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		n.RemoveChild(c)
		c = next
	}
}

func insertHTMLTableColumn(trNodes []*nethtml.Node, headerRowIdx int, insertCol int, title string, thStyle string, isQR bool) {
	for idx, tr := range trNodes {
		if idx < headerRowIdx {
			continue
		}
		cells := collectHTMLRowCells(tr)
		var cell *nethtml.Node
		if idx == headerRowIdx {
			cell = &nethtml.Node{
				Type:     nethtml.ElementNode,
				DataAtom: atom.Th,
				Data:     "th",
				Attr:     []nethtml.Attribute{{Key: "style", Val: thStyle}},
			}
			cell.AppendChild(&nethtml.Node{Type: nethtml.TextNode, Data: title})
		} else if isQR {
			cell = &nethtml.Node{
				Type:     nethtml.ElementNode,
				DataAtom: atom.Td,
				Data:     "td",
				Attr: []nethtml.Attribute{
					{Key: "class", Val: "qr-cell"},
					{Key: "width", Val: "136"},
					{Key: "height", Val: "136"},
					{Key: "align", Val: "center"},
					{Key: "valign", Val: "middle"},
					{Key: "style", Val: "color: #94a3b8;"},
				},
			}
			cell.AppendChild(&nethtml.Node{Type: nethtml.TextNode, Data: "-"})
		} else {
			cell = &nethtml.Node{
				Type:     nethtml.ElementNode,
				DataAtom: atom.Td,
				Data:     "td",
				Attr:     []nethtml.Attribute{{Key: "style", Val: "color: #94a3b8;"}},
			}
			cell.AppendChild(&nethtml.Node{Type: nethtml.TextNode, Data: "未搭建"})
		}

		if insertCol >= 0 && insertCol < len(cells) {
			tr.InsertBefore(cell, cells[insertCol])
		} else {
			tr.AppendChild(cell)
		}
	}
}

func ensureHTMLRowCellCount(tr *nethtml.Node, minCount int) []*nethtml.Node {
	cells := collectHTMLRowCells(tr)
	for len(cells) < minCount {
		td := &nethtml.Node{Type: nethtml.ElementNode, DataAtom: atom.Td, Data: "td"}
		tr.AppendChild(td)
		cells = append(cells, td)
	}
	return cells
}

func updateHTMLMiddleLinkCell(middleCell *nethtml.Node, linkCell *nethtml.Node, middleLink string) {
	if linkClass := getHTMLAttr(linkCell, "class"); linkClass != "" {
		setHTMLAttr(middleCell, "class", linkClass)
	} else if getHTMLAttr(middleCell, "class") == "" {
		setHTMLAttr(middleCell, "class", "mono")
	}
	if linkStyle := getHTMLAttr(linkCell, "style"); linkStyle != "" {
		setHTMLAttr(middleCell, "style", linkStyle)
	} else {
		removeHTMLAttr(middleCell, "style")
	}
	clearHTMLChildren(middleCell)
	middleCell.AppendChild(&nethtml.Node{
		Type: nethtml.TextNode,
		Data: middleLink,
	})
}

func findHTMLImgDimensions(cell *nethtml.Node) (string, string) {
	if cell == nil {
		return "120", "120"
	}
	var walk func(*nethtml.Node) *nethtml.Node
	walk = func(n *nethtml.Node) *nethtml.Node {
		if n == nil {
			return nil
		}
		if n.Type == nethtml.ElementNode && n.DataAtom == atom.Img {
			return n
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if found := walk(c); found != nil {
				return found
			}
		}
		return nil
	}
	img := walk(cell)
	if img == nil {
		return "120", "120"
	}
	w := strings.TrimSpace(getHTMLAttr(img, "width"))
	h := strings.TrimSpace(getHTMLAttr(img, "height"))
	if w == "" {
		w = "120"
	}
	if h == "" {
		h = "120"
	}
	return w, h
}

func updateHTMLMiddleQRCell(qrCell *nethtml.Node, directQRCell *nethtml.Node, middleLink string) error {
	pngBytes, err := qrcode.Encode(middleLink, qrcode.Medium, 256)
	if err != nil {
		return err
	}
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	imgWidth, imgHeight := findHTMLImgDimensions(directQRCell)

	if directClass := getHTMLAttr(directQRCell, "class"); directClass != "" {
		setHTMLAttr(qrCell, "class", directClass)
	} else if getHTMLAttr(qrCell, "class") == "" {
		setHTMLAttr(qrCell, "class", "qr-cell")
	}
	if directStyle := getHTMLAttr(directQRCell, "style"); directStyle != "" {
		setHTMLAttr(qrCell, "style", directStyle)
	} else {
		removeHTMLAttr(qrCell, "style")
	}
	if getHTMLAttr(qrCell, "width") == "" {
		setHTMLAttr(qrCell, "width", "136")
	}
	if getHTMLAttr(qrCell, "height") == "" {
		setHTMLAttr(qrCell, "height", "136")
	}
	if getHTMLAttr(qrCell, "align") == "" {
		setHTMLAttr(qrCell, "align", "center")
	}
	if getHTMLAttr(qrCell, "valign") == "" {
		setHTMLAttr(qrCell, "valign", "middle")
	}

	clearHTMLChildren(qrCell)
	qrCell.AppendChild(&nethtml.Node{
		Type:     nethtml.ElementNode,
		DataAtom: atom.Img,
		Data:     "img",
		Attr: []nethtml.Attribute{
			{Key: "src", Val: dataURI},
			{Key: "width", Val: imgWidth},
			{Key: "height", Val: imgHeight},
			{Key: "alt", Val: "中转加速二维码"},
		},
	})
	return nil
}

func insertStringAt(values []string, index int, value string) []string {
	if index < 0 || index >= len(values) {
		return append(values, value)
	}
	values = append(values, "")
	copy(values[index+1:], values[index:])
	values[index] = value
	return values
}
