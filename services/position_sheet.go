package services

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
)

var PositionsSheet = Sheet[models.AdminPosition]{
	Name: "positions", Label: "岗位", Columns: []string{"岗位名称", "岗位编码", "排序", "状态", "备注"},
	Allow: func(_ context.Context, user *models.AdminUser, t models.AdminTransfer) bool {
		return user.Can("admin.positions.index") && user.Can("admin.positions."+t.Kind)
	},
	Query: func(_ context.Context, filters models.TransferFilters) *model.Builder[models.AdminPosition] {
		q := model.Query[models.AdminPosition]()
		if keyword := strings.TrimSpace(filters.Keyword); keyword != "" {
			q = q.WhereGroup(func(q *model.Builder[models.AdminPosition]) *model.Builder[models.AdminPosition] {
				return q.Where("name", "like", "%"+keyword+"%").OrWhere("code", "like", "%"+keyword+"%")
			})
		}
		if name := strings.TrimSpace(filters.Name); name != "" {
			q = q.Where("name", "like", "%"+name+"%")
		}
		if code := strings.TrimSpace(filters.Code); code != "" {
			q = q.Where("code", "like", "%"+code+"%")
		}
		if filters.Status != 0 {
			q = q.WhereEq("status", filters.Status)
		}
		return q
	},
	Values: func(p models.AdminPosition) []string {
		return []string{p.Name, p.Code, strconv.Itoa(p.Sort), strconv.Itoa(p.Status), p.Remark}
	},
	Parse:       parsePosition,
	Validate:    validatePositions,
	Transaction: ChangeDirectory,
	Audit:       func(p models.AdminPosition) any { return p },
}.Resource()

func parsePosition(ctx context.Context, line int, cols []string) (models.AdminPosition, error) {
	var p models.AdminPosition
	for i, v := range cols {
		if utf8.RuneCountInString(v) > 255 {
			return p, web.Errorf(422, "第 %d 行第 %d 列超过 255 个字符", line, i+1)
		}
	}
	if cols[0] == "" || cols[1] == "" {
		return p, web.Errorf(422, "第 %d 行「岗位名称」和「岗位编码」不能为空", line)
	}
	if cols[2] == "" {
		cols[2] = "0"
	}
	if cols[3] == "" {
		cols[3] = "1"
	}
	sort, err := strconv.ParseInt(cols[2], 10, 32)
	if err != nil {
		return p, web.Errorf(422, "第 %d 行「排序」必须是整数", line)
	}
	status, err := strconv.Atoi(cols[3])
	if err != nil || status < 1 || status > 2 {
		return p, web.Errorf(422, "第 %d 行「状态」应为 1 或 2", line)
	}
	p = models.AdminPosition{Name: cols[0], Code: cols[1], Status: status, Sort: int(sort), Remark: cols[4]}
	err = p.Creating(ctx)
	return p, err
}

func validatePositions(ctx context.Context, rows []models.AdminPosition, lines []int) error {
	codes := make([]string, len(rows))
	seen := map[string]int{}
	for i, row := range rows {
		key := strings.ToLower(row.Code)
		if line, found := seen[key]; found {
			return web.Errorf(422, "第 %d 行「岗位编码」与第 %d 行重复", lines[i], line)
		}
		codes[i], seen[key] = row.Code, lines[i]
	}
	for chunk := range slices.Chunk(codes, 500) {
		existing, err := model.Query[models.AdminPosition]().WhereIn("code", chunk).Get(ctx)
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			return web.Errorf(422, "第 %d 行「岗位编码」已存在", seen[strings.ToLower(existing[0].Code)])
		}
	}
	return nil
}
