package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// statusErr 带 HTTP 状态码的业务错误，供 REST handler 精确映射 400/404/500，同时给 AI 工具返回可读文案。
type statusErr struct {
	status int
	msg    string
}

func (e *statusErr) Error() string { return e.msg }

func failStatusErr(c *gin.Context, err error) {
	if se, ok := errors.AsType[*statusErr](err); ok {
		Fail(c, se.status, se.msg)
		return
	}
	Fail(c, http.StatusInternalServerError, err.Error())
}

// envelope 统一响应结构。
type envelope struct {
	Success bool   `json:"success"` // 是否成功
	Msg     string `json:"msg"`     // 提示信息
	Data    any    `json:"data"`    // 数据载荷
}

// enabledReq 通用启停请求。
type enabledReq struct {
	Enabled bool `json:"enabled"` // 目标状态
}

// deletedResp 删除成功响应。
type deletedResp struct {
	Deleted uint `json:"deleted"` // 被删除的资源 ID
}

// OK 输出统一成功响应。
func OK(c *gin.Context, data any) {
	c.JSON(http.StatusOK, envelope{Success: true, Msg: "ok", Data: data})
}

// OKWarn 输出成功响应并附带警告：操作本身已生效（数据已落库），但有附带事项需要用户知晓，
// 如内核热应用失败已回滚（msg 携带原因），前端据 msg 弹警告提示。
func OKWarn(c *gin.Context, data any, msg string) {
	c.JSON(http.StatusOK, envelope{Success: true, Msg: msg, Data: data})
}

// Fail 输出统一失败响应（HTTP 状态码 + envelope msg）。
func Fail(c *gin.Context, status int, msg string) {
	c.JSON(status, envelope{Success: false, Msg: msg})
}

// idParam 从路径参数解析资源 ID；非法时已输出 400 并返回 false。
func idParam(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		Fail(c, http.StatusBadRequest, "参数错误: 非法的 ID")
		return 0, false
	}
	return uint(id), true
}

const (
	defaultPageSize = 20  // 列表分页默认每页条数
	maxPageSize     = 200 // 单页最大条数上限
)

// pageQuery 列表分页请求参数。
type pageQuery struct {
	Page     int  // 页码（从 1 开始）
	PageSize int  // 每页条数
	All      bool // 是否返回全部（下拉选项等场景用）
}

// parsePageQuery 解析 query 中的 page / pageSize / all 参数。
func parsePageQuery(c *gin.Context) pageQuery {
	if raw := c.Query("all"); raw == "true" || raw == "1" {
		return pageQuery{Page: 1, All: true}
	}
	page, _ := strconv.Atoi(c.Query("page"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(c.Query("pageSize"))
	if pageSize <= 0 {
		pageSize = defaultPageSize
	} else if pageSize > maxPageSize {
		pageSize = maxPageSize
	}
	return pageQuery{Page: page, PageSize: pageSize}
}

// pageResp 通用分页列表响应。
type pageResp[T any] struct {
	Items        []T    `json:"items"`                  // 当前页记录
	Total        int64  `json:"total"`                  // 总记录数
	Page         int    `json:"page"`                   // 当前页码
	PageSize     int    `json:"pageSize"`               // 每页条数
	EnabledTotal *int64 `json:"enabledTotal,omitempty"` // 启用总数（部分资源统计用）
}
