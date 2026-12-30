package services

import (
	"bufio"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"go.laravel.com/web"

	"github.com/xuri/excelize/v2"
)

const (
	SyncImportRows  = 2000
	SyncImportBytes = 5 << 20
	SyncExportRows  = 10000
)

func SheetFormat(format string) bool { return format == "csv" || format == "xlsx" }

// ReadSheet consumes at most limit data rows. Excel may omit empty trailing
// cells, so normalize their length to the shared template.
func ReadSheet(ctx context.Context, src io.Reader, format string, columns []string, limit int, accept func(int, []string) error) (int, error) {
	var next func() ([]string, error)
	switch format {
	case "csv":
		csvReader := csv.NewReader(bufio.NewReader(src))
		csvReader.FieldsPerRecord = -1
		next = csvReader.Read
	case "xlsx":
		book, err := excelize.OpenReader(src, excelize.Options{UnzipSizeLimit: 128 << 20, UnzipXMLSizeLimit: 8 << 20})
		if err != nil {
			return 0, web.Errorf(422, "无法读取 XLSX 工作簿")
		}
		defer book.Close()
		rows, err := book.Rows(book.GetSheetName(0))
		if err != nil {
			return 0, web.Errorf(422, "工作簿缺少数据表")
		}
		defer rows.Close()
		next = func() ([]string, error) {
			if !rows.Next() {
				if err := rows.Error(); err != nil {
					return nil, err
				}
				return nil, io.EOF
			}
			return rows.Columns()
		}
	default:
		return 0, web.Errorf(422, "仅支持 CSV 和 XLSX")
	}
	count := 0
	for line := 1; limit <= 0 || count < limit; line++ {
		if err := ctx.Err(); err != nil {
			return count, err
		}
		values, err := next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || len(values) > len(columns) {
			return count, web.Errorf(422, "第 %d 行格式错误，请对照模板", line)
		}
		for i, s := range values {
			if !utf8.ValidString(s) {
				return count, web.Errorf(422, "第 %d 行编码无效，请使用 UTF-8", line)
			}
			values[i] = strings.TrimSpace(s)
		}
		if line == 1 {
			if len(values) > 0 {
				values[0] = strings.TrimPrefix(values[0], "\ufeff")
			}
			if !slices.Equal(values, columns) {
				return 0, web.Errorf(422, "第 1 行表头不匹配，请使用导入模板")
			}
			continue
		}
		if !slices.ContainsFunc(values, func(v string) bool { return v != "" }) {
			continue
		}
		if len(values) < len(columns) {
			values = append(values, make([]string, len(columns)-len(values))...)
		}
		if err := accept(line, values); err != nil {
			return count, err
		}
		count++
	}
	if count == 0 {
		return 0, web.Errorf(422, "未找到可导入的数据")
	}
	return count, nil
}

// MakeSheet writes to a private temporary file, so an error never exposes a
// partial download. The caller removes the file after sending or persisting it.
func MakeSheet(format string, columns []string, produce func(func([]string) error) error) (string, error) {
	if !SheetFormat(format) {
		return "", web.Errorf(422, "仅支持 CSV 和 XLSX")
	}
	tmp, err := os.CreateTemp("", "admin-sheet-*."+format)
	if err != nil {
		return "", err
	}
	path := tmp.Name()
	err = writeSheet(tmp, format, columns, produce)
	if err = errors.Join(err, tmp.Close()); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func writeSheet(out io.Writer, format string, columns []string, produce func(func([]string) error) error) error {
	if format == "csv" {
		if _, err := io.WriteString(out, "\ufeff"); err != nil {
			return err
		}
		writer := csv.NewWriter(out)
		if err := writer.Write(columns); err != nil {
			return err
		}
		if err := produce(func(values []string) error {
			// Spreadsheet programs must treat user-supplied cells as text.
			row := slices.Clone(values)
			for i, v := range row {
				if value := strings.TrimLeft(v, " "); value != "" && strings.ContainsRune("=+-@\t\r\n", rune(value[0])) {
					row[i] = "'" + v
				}
			}
			return writer.Write(row)
		}); err != nil {
			return err
		}
		writer.Flush()
		return writer.Error()
	}
	book := excelize.NewFile()
	defer book.Close()
	writer, err := book.NewStreamWriter(book.GetSheetName(0))
	if err != nil {
		return err
	}
	line := 0
	appendRow := func(values []string) error {
		line++
		cell, err := excelize.CoordinatesToCellName(1, line)
		if err != nil {
			return err
		}
		row := make([]any, len(values))
		for i, v := range values {
			// Excelize silently truncates cells past Excel's UTF-16 limit.
			if len(v) > excelize.TotalCellChars {
				length := 0
				for _, r := range v {
					length += utf16.RuneLen(r)
				}
				if length > excelize.TotalCellChars {
					return web.Errorf(422, "第 %d 行第 %d 列超过 XLSX 单元格上限，请导出 CSV", line, i+1)
				}
			}
			row[i] = v
		}
		return writer.SetRow(cell, row)
	}
	if err = appendRow(columns); err != nil {
		return err
	}
	if err = produce(appendRow); err != nil {
		return err
	}
	if err = writer.Flush(); err != nil {
		return err
	}
	return book.Write(out)
}
