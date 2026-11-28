// Package api 提供管理面板使用的 RESTful 接口。
package api

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"proxygate/internal/apperr"
)

// Response 统一响应结构。
type Response struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Page 分页数据。
type Page struct {
	List     any   `json:"list"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"pageSize"`
}

func ok(c *gin.Context, data any) {
	c.JSON(http.StatusOK, Response{Code: 0, Message: "ok", Data: data})
}

func okPage(c *gin.Context, list any, total int64, page, pageSize int) {
	ok(c, Page{List: list, Total: total, Page: page, PageSize: pageSize})
}

func created(c *gin.Context, data any) {
	c.JSON(http.StatusCreated, Response{Code: 0, Message: "ok", Data: data})
}

func fail(c *gin.Context, err error) {
	ae := apperr.From(err)
	if ae.Status >= 500 {
		logError(c, ae)
	}
	c.AbortWithStatusJSON(ae.Status, Response{Code: ae.Code, Message: ae.Message})
}

// badRequest 用于参数绑定失败。
func badRequest(c *gin.Context, msg string) {
	fail(c, apperr.BadRequest(msg))
}

func idParam(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		badRequest(c, "ID 无效")
		return 0, false
	}
	return id, true
}

func queryInt(c *gin.Context, key string, def int) int {
	raw := c.Query(key)
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return v
}

func queryInt64(c *gin.Context, key string, def int64) int64 {
	raw := c.Query(key)
	if raw == "" {
		return def
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return def
	}
	return v
}

func queryBoolPtr(c *gin.Context, key string) *bool {
	raw := c.Query(key)
	if raw == "" {
		return nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return nil
	}
	return &v
}
