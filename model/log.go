package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"gorm.io/gorm"
)

func applyExplicitLogTextFilter(tx *gorm.DB, column string, value string) (*gorm.DB, error) {
	if value == "" {
		return tx, nil
	}
	if strings.Contains(value, "%") {
		condition, pattern, err := buildLogLikeCondition(column, value)
		if err != nil {
			return nil, err
		}
		return tx.Where(condition, pattern), nil
	}
	return tx.Where(column+" = ?", value), nil
}

func applyLogUsernameFilter(tx *gorm.DB, column string, username string) (*gorm.DB, error) {
	if username == "" || strings.Contains(username, "%") {
		return applyExplicitLogTextFilter(tx, column, username)
	}
	var user User
	err := DB.WithContext(tx.Statement.Context).Select("id").Where("username = ?", username).Take(&user).Error
	if err == nil {
		return tx.Where("logs.user_id = ?", user.Id), nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	return applyExplicitLogTextFilter(tx, column, username)
}

func buildLogLikeCondition(column string, value string) (string, string, error) {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		pattern, err := sanitizeClickHouseLikePattern(value)
		if err != nil {
			return "", "", err
		}
		return column + " LIKE ?", pattern, nil
	}

	pattern, err := sanitizeLikePattern(value)
	if err != nil {
		return "", "", err
	}
	return column + " LIKE ? ESCAPE '!'", pattern, nil
}

func sanitizeClickHouseLikePattern(input string) (string, error) {
	input = strings.ReplaceAll(input, `\`, `\\`)
	input = strings.ReplaceAll(input, `_`, `\_`)

	if err := validateLikePattern(input); err != nil {
		return "", err
	}
	return input, nil
}

type Log struct {
	Id                int    `json:"id" gorm:"index:idx_created_at_id,priority:2;index:idx_user_id_id,priority:2"`
	UserId            int    `json:"user_id" gorm:"index;index:idx_user_id_id,priority:1"`
	CreatedAt         int64  `json:"created_at" gorm:"bigint;index:idx_created_at_id,priority:1;index:idx_created_at_type"`
	Type              int    `json:"type" gorm:"index:idx_created_at_type"`
	Content           string `json:"content"`
	Username          string `json:"username" gorm:"index;index:index_username_model_name,priority:2;default:''"`
	TokenName         string `json:"token_name" gorm:"index;default:''"`
	ModelName         string `json:"model_name" gorm:"index;index:index_username_model_name,priority:1;default:''"`
	Quota             int    `json:"quota" gorm:"default:0"`
	PromptTokens      int    `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens  int    `json:"completion_tokens" gorm:"default:0"`
	UseTime           int    `json:"use_time" gorm:"default:0"`
	IsStream          bool   `json:"is_stream"`
	ChannelId         int    `json:"channel" gorm:"index"`
	ChannelName       string `json:"channel_name" gorm:"->"`
	TokenId           int    `json:"token_id" gorm:"default:0;index"`
	Group             string `json:"group" gorm:"index"`
	Ip                string `json:"ip" gorm:"index;default:''"`
	RequestId         string `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_logs_request_id;default:''"`
	UpstreamRequestId string `json:"upstream_request_id,omitempty" gorm:"type:varchar(128);index:idx_logs_upstream_request_id;default:''"`
	Other             string `json:"other"`
}

// don't use iota, avoid change log type value
const (
	LogTypeUnknown = 0
	LogTypeTopup   = 1
	LogTypeConsume = 2
	LogTypeManage  = 3
	LogTypeSystem  = 4
	LogTypeError   = 5
	LogTypeRefund  = 6
	LogTypeLogin   = 7
)

func ensureLogRequestId(log *Log) {
	if log != nil && log.RequestId == "" {
		log.RequestId = common.NewRequestId()
	}
}

func createLog(log *Log) error {
	ensureLogRequestId(log)
	return LOG_DB.Create(log).Error
}

func clickHouseLogOrder(prefix string) string {
	return prefix + "created_at desc, " + prefix + "request_id desc"
}

func assignDisplayLogIds(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].Id = startIdx + i + 1
	}
}

func formatUserLogs(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].ChannelName = ""
		var otherMap map[string]interface{}
		otherMap, _ = common.StrToMap(logs[i].Other)
		if otherMap != nil {
			// Remove admin-only debug fields.
			delete(otherMap, "admin_info")
			// Remove operation-audit details (operator/route info), admin-only.
			delete(otherMap, "audit_info")
			// delete(otherMap, "reject_reason")
			delete(otherMap, "stream_status")
		}
		logs[i].Other = common.MapToJsonStr(otherMap)
	}
	assignDisplayLogIds(logs, startIdx)
}

func GetLogByTokenId(tokenId int) (logs []*Log, err error) {
	order := "id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("")
	}
	err = LOG_DB.Model(&Log{}).Where("token_id = ?", tokenId).Order(order).Limit(common.MaxRecentItems).Find(&logs).Error
	formatUserLogs(logs, 0)
	return logs, err
}

func RecordLog(userId int, logType int, content string) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// RecordLogWithAdminInfo 记录操作日志，并将管理员相关信息存入 Other.admin_info，
func RecordLogWithAdminInfo(userId int, logType int, content string, adminInfo map[string]interface{}) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	if len(adminInfo) > 0 {
		other := map[string]interface{}{
			"admin_info": adminInfo,
		}
		log.Other = common.MapToJsonStr(other)
	}
	if err := createLog(log); err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// buildOpField 构建语言无关的操作描述（写入 Other.op）。
// 前端依据 action(稳定操作标识) + params(结构化参数) 在渲染期用 i18n 本地化展示，
// 因此不在数据库中存储自然语言句子。
func buildOpField(action string, params map[string]interface{}) map[string]interface{} {
	op := map[string]interface{}{
		"action": action,
	}
	if len(params) > 0 {
		op["params"] = params
	}
	return op
}

// RecordLoginLog 记录用户登录成功的审计日志（type=LogTypeLogin）。
// username 由调用方传入（登录流程已持有用户对象），避免额外的数据库查询。
// content 为英文兜底文本（用于导出）；action+params 供前端本地化渲染。
// extra 可携带 login_method、user_agent 等附加信息（普通用户可见）。
func RecordLoginLog(userId int, username string, content string, ip string, action string, params map[string]interface{}, extra map[string]interface{}) {
	other := map[string]interface{}{}
	for k, v := range extra {
		other[k] = v
	}
	other["op"] = buildOpField(action, params)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeLogin,
		Content:   content,
		Ip:        ip,
		Other:     common.MapToJsonStr(other),
	}
	if err := createLog(log); err != nil {
		common.SysLog("failed to record login log: " + err.Error())
	}
}

// RecordOperationAuditLog 记录管理/高危操作审计日志（type=LogTypeManage）。
// logUserId 为日志归属者，管理审计日志应归属实际操作者；目标资源/用户放入
// action params。username 内部按 logUserId 查询。content 为英文兜底文本（供导出使用）。
// action+params 写入 Other.op，供前端本地化渲染（普通用户可见，不含敏感信息）。
// adminInfo 存放操作者身份（写入 Other.admin_info，普通用户查询时剥离）；
// auditInfo 存放路由/方法/结果等中间件兜底信息（写入 Other.audit_info，普通用户查询时剥离）。
func RecordOperationAuditLog(logUserId int, content string, ip string, action string, params map[string]interface{}, adminInfo map[string]interface{}, auditInfo map[string]interface{}) error {
	username, _ := GetUsernameById(logUserId, false)
	other := map[string]interface{}{
		"op": buildOpField(action, params),
	}
	if len(adminInfo) > 0 {
		other["admin_info"] = adminInfo
	}
	if len(auditInfo) > 0 {
		other["audit_info"] = auditInfo
	}
	log := &Log{
		UserId:    logUserId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeManage,
		Content:   content,
		Ip:        ip,
		Other:     common.MapToJsonStr(other),
	}
	if err := createLog(log); err != nil {
		common.SysLog("failed to record operation audit log: " + err.Error())
		return err
	}
	return nil
}

func RecordTopupLog(userId int, content string, callerIp string, paymentMethod string, callbackPaymentMethod string) {
	username, _ := GetUsernameById(userId, false)
	adminInfo := map[string]interface{}{
		"server_ip":               common.GetIp(),
		"node_name":               common.NodeName,
		"caller_ip":               callerIp,
		"payment_method":          paymentMethod,
		"callback_payment_method": callbackPaymentMethod,
		"version":                 common.Version,
	}
	other := map[string]interface{}{
		"admin_info": adminInfo,
	}
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeTopup,
		Content:   content,
		Ip:        callerIp,
		Other:     common.MapToJsonStr(other),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record topup log: " + err.Error())
	}
}

func RecordErrorLog(c *gin.Context, userId int, channelId int, modelName string, tokenName string, content string, tokenId int, useTimeSeconds int,
	isStream bool, group string, other map[string]interface{}) {
	logger.LogInfo(c, fmt.Sprintf("record error log: userId=%d, channelId=%d, modelName=%s, tokenName=%s, content=%s", userId, channelId, modelName, tokenName, common.LocalLogPreview(content)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	otherStr := common.MapToJsonStr(other)
	// 判断是否需要记录 IP
	needRecordIp := false
	if settingMap, err := GetUserSetting(userId, false); err == nil {
		if settingMap.RecordIpLog {
			needRecordIp = true
		}
	}
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        common.GetTimestamp(),
		Type:             LogTypeError,
		Content:          content,
		PromptTokens:     0,
		CompletionTokens: 0,
		TokenName:        tokenName,
		ModelName:        modelName,
		Quota:            0,
		ChannelId:        channelId,
		TokenId:          tokenId,
		UseTime:          useTimeSeconds,
		IsStream:         isStream,
		Group:            group,
		Ip: func() string {
			if needRecordIp {
				return c.ClientIP()
			}
			return ""
		}(),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	err := createLog(log)
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
}

type RecordConsumeLogParams struct {
	ChannelId        int                    `json:"channel_id"`
	PromptTokens     int                    `json:"prompt_tokens"`
	CompletionTokens int                    `json:"completion_tokens"`
	ModelName        string                 `json:"model_name"`
	TokenName        string                 `json:"token_name"`
	Quota            int                    `json:"quota"`
	Content          string                 `json:"content"`
	TokenId          int                    `json:"token_id"`
	UseTimeSeconds   int                    `json:"use_time_seconds"`
	IsStream         bool                   `json:"is_stream"`
	Group            string                 `json:"group"`
	Other            map[string]interface{} `json:"other"`
}

func RecordConsumeLog(c *gin.Context, userId int, params RecordConsumeLogParams) error {
	if !common.LogConsumeEnabled {
		if _, verified := VerifiedACUMemCall(c); verified {
			return errors.New("acu-mem consumption logging is disabled")
		}
		return nil
	}
	applyACUMemConsumeSource(c, &params)
	if fingerprint := c.GetString("acu_creative_fingerprint"); fingerprint != "" {
		if params.Other == nil {
			params.Other = map[string]interface{}{}
		}
		params.Other["acu_creative_applied"] = fingerprint
	}
	logger.LogInfo(c, fmt.Sprintf("record consume log: userId=%d, params=%s", userId, common.GetJsonString(params)))
	log := newConsumeLog(c, userId, params)
	err := createLog(log)
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
	exportConsumeLog(log)
	return err
}

func newConsumeLog(c *gin.Context, userID int, params RecordConsumeLogParams) *Log {
	// 判断是否需要记录 IP
	needRecordIp := false
	if settingMap, err := GetUserSetting(userID, false); err == nil {
		if settingMap.RecordIpLog {
			needRecordIp = true
		}
	}
	return &Log{
		UserId:           userID,
		Username:         c.GetString("username"),
		CreatedAt:        common.GetTimestamp(),
		Type:             LogTypeConsume,
		Content:          params.Content,
		PromptTokens:     params.PromptTokens,
		CompletionTokens: params.CompletionTokens,
		TokenName:        params.TokenName,
		ModelName:        params.ModelName,
		Quota:            params.Quota,
		ChannelId:        params.ChannelId,
		TokenId:          params.TokenId,
		UseTime:          params.UseTimeSeconds,
		IsStream:         params.IsStream,
		Group:            params.Group,
		Ip: func() string {
			if needRecordIp {
				return c.ClientIP()
			}
			return ""
		}(),
		RequestId:         c.GetString(common.RequestIdKey),
		UpstreamRequestId: c.GetString(common.UpstreamRequestIdKey),
		Other:             common.MapToJsonStr(params.Other),
	}
}

func exportConsumeLog(log *Log) {
	if common.DataExportEnabled {
		LogQuotaData(QuotaDataLogParams{
			UserID:    log.UserId,
			Username:  log.Username,
			ModelName: log.ModelName,
			Quota:     log.Quota,
			CreatedAt: log.CreatedAt,
			TokenUsed: log.PromptTokens + log.CompletionTokens,
			UseGroup:  log.Group,
			TokenID:   log.TokenId,
			ChannelID: log.ChannelId,
			NodeName:  common.NodeName,
		})
	}
}

func applyACUMemConsumeSource(c *gin.Context, params *RecordConsumeLogParams) {
	if _, verified := VerifiedACUMemCall(c); !verified {
		return
	}
	if params.Other == nil {
		params.Other = make(map[string]interface{})
	}
	params.Other["source"] = ACUMemSource
	if params.Content == "" {
		params.Content = ACUMemSource
	} else {
		params.Content = ACUMemSource + " · " + params.Content
	}
}

// RecordACUPendingConsumeLog creates the zero-cost request placeholder used by
// the asynchronous ACU Usage Finalize flow. If Finalize won the race and
// already wrote the log, this function deliberately leaves it untouched.
func RecordACUPendingConsumeLog(c *gin.Context, userId int, params RecordConsumeLogParams) error {
	if !common.LogConsumeEnabled {
		return errors.New("consumption logging is disabled")
	}
	requestId := c.GetString(common.RequestIdKey)
	if requestId == "" {
		logger.LogError(c, "failed to record ACU pending log: request id is empty")
		return errors.New("request id is empty")
	}
	params.Content = "ACU usage pending finalize"
	applyACUMemConsumeSource(c, &params)
	log := &Log{
		UserId:            userId,
		Username:          c.GetString("username"),
		CreatedAt:         common.GetTimestamp(),
		Type:              LogTypeConsume,
		Content:           params.Content,
		TokenName:         params.TokenName,
		ModelName:         params.ModelName,
		Quota:             0,
		PromptTokens:      0,
		CompletionTokens:  0,
		UseTime:           params.UseTimeSeconds,
		IsStream:          params.IsStream,
		ChannelId:         params.ChannelId,
		TokenId:           params.TokenId,
		Group:             params.Group,
		RequestId:         requestId,
		UpstreamRequestId: c.GetString(common.UpstreamRequestIdKey),
		Other:             common.MapToJsonStr(params.Other),
	}
	var existing Log
	err := LOG_DB.Where("user_id = ? AND token_id = ? AND request_id = ? AND type = ?", userId, params.TokenId, requestId, LogTypeConsume).First(&existing).Error
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		logger.LogError(c, "failed to query ACU pending log: "+err.Error())
		return err
	}
	if err := createLog(log); err != nil {
		logger.LogError(c, "failed to record ACU pending log: "+err.Error())
		return err
	}
	return nil
}

type RecordTaskBillingLogParams struct {
	UserId    int
	LogType   int
	Content   string
	ChannelId int
	ModelName string
	Quota     int
	TokenId   int
	Group     string
	Other     map[string]interface{}
	NodeName  string // 任务发起节点；为空时回退当前节点
}

func RecordTaskBillingLog(params RecordTaskBillingLogParams) error {
	if params.LogType == LogTypeConsume && !common.LogConsumeEnabled {
		return nil
	}
	username, _ := GetUsernameById(params.UserId, false)
	tokenName := ""
	if params.TokenId > 0 {
		if token, err := GetTokenById(params.TokenId); err == nil {
			tokenName = token.Name
		}
	}
	createdAt := common.GetTimestamp()
	log := &Log{
		UserId:    params.UserId,
		Username:  username,
		CreatedAt: createdAt,
		Type:      params.LogType,
		Content:   params.Content,
		TokenName: tokenName,
		ModelName: params.ModelName,
		Quota:     params.Quota,
		ChannelId: params.ChannelId,
		TokenId:   params.TokenId,
		Group:     params.Group,
		Other:     common.MapToJsonStr(params.Other),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record task billing log: " + err.Error())
	}
	if params.LogType == LogTypeConsume && common.DataExportEnabled {
		nodeName := params.NodeName
		if nodeName == "" {
			nodeName = common.NodeName
		}
		LogQuotaData(QuotaDataLogParams{
			UserID:    params.UserId,
			Username:  username,
			ModelName: params.ModelName,
			Quota:     params.Quota,
			CreatedAt: createdAt,
			UseGroup:  params.Group,
			TokenID:   params.TokenId,
			ChannelID: params.ChannelId,
			NodeName:  nodeName,
		})
	}
	return err
}

func GetAllLogs(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, startIdx int, num int, channel int, group string, requestId string, upstreamRequestId string) (logs []*Log, total int64, err error) {
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB
	} else {
		tx = LOG_DB.Where("logs.type = ?", logType)
	}

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tx, err = applyLogUsernameFilter(tx, "logs.username", username); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if channel != 0 {
		tx = tx.Where("logs.channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	err = tx.Model(&Log{}).Count(&total).Error
	if err != nil {
		return nil, 0, err
	}
	order := "logs.created_at desc, logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	err = tx.Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		return nil, 0, err
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		assignDisplayLogIds(logs, startIdx)
	}

	channelIds := types.NewSet[int]()
	for _, log := range logs {
		if log.ChannelId != 0 {
			channelIds.Add(log.ChannelId)
		}
	}

	if channelIds.Len() > 0 {
		var channels []struct {
			Id   int    `gorm:"column:id"`
			Name string `gorm:"column:name"`
		}
		if common.MemoryCacheEnabled {
			// Cache get channel
			for _, channelId := range channelIds.Items() {
				if cacheChannel, err := CacheGetChannel(channelId); err == nil {
					channels = append(channels, struct {
						Id   int    `gorm:"column:id"`
						Name string `gorm:"column:name"`
					}{
						Id:   channelId,
						Name: cacheChannel.Name,
					})
				}
			}
		} else {
			// Bulk query channels from DB
			if err = DB.Table("channels").Select("id, name").Where("id IN ?", channelIds.Items()).Find(&channels).Error; err != nil {
				return logs, total, err
			}
		}
		channelMap := make(map[int]string, len(channels))
		for _, channel := range channels {
			channelMap[channel.Id] = channel.Name
		}
		for i := range logs {
			logs[i].ChannelName = channelMap[logs[i].ChannelId]
		}
	}

	return logs, total, err
}

const logSearchCountLimit = 10000

func GetUserLogs(userId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, startIdx int, num int, group string, requestId string, upstreamRequestId string) (logs []*Log, total int64, err error) {
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB.Where("logs.user_id = ?", userId)
	} else {
		tx = LOG_DB.Where("logs.user_id = ? and logs.type = ?", userId, logType)
	}

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	err = tx.Model(&Log{}).Limit(logSearchCountLimit).Count(&total).Error
	if err != nil {
		common.SysError("failed to count user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}
	order := "logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	err = tx.Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		common.SysError("failed to search user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}

	formatUserLogs(logs, startIdx)
	return logs, total, err
}

func GetUserACUTimelineLogs(userID int, from, to int64) (logs []*Log, err error) {
	err = LOG_DB.Where("user_id = ? AND created_at >= ? AND created_at <= ? AND other LIKE ?", userID, from, to, "%acu_logical_request_id%").
		Order("created_at asc, id asc").Limit(5000).Find(&logs).Error
	return logs, err
}

const AllUsersACUTimelineLogLimit = 500

func GetAllUsersACUTimelineLogs(from, to int64) (logs []*Log, truncated bool, err error) {
	order := "created_at desc, id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("")
	}
	err = LOG_DB.Where(
		"created_at >= ? AND created_at <= ? AND type IN ? AND other LIKE ?",
		from,
		to,
		[]int{LogTypeConsume, LogTypeError},
		"%acu_logical_request_id%",
	).Order(order).Limit(AllUsersACUTimelineLogLimit + 1).Find(&logs).Error
	if err != nil {
		return nil, false, err
	}
	if len(logs) > AllUsersACUTimelineLogLimit {
		logs = logs[:AllUsersACUTimelineLogLimit]
		truncated = true
	}
	for left, right := 0, len(logs)-1; left < right; left, right = left+1, right-1 {
		logs[left], logs[right] = logs[right], logs[left]
	}
	return logs, truncated, nil
}

type Stat struct {
	Quota                  int    `json:"quota"`
	Rpm                    int    `json:"rpm"`
	Tpm                    int    `json:"tpm"`
	UserChargeCNY          string `json:"user_charge_cny"`
	ExactChargeCount       int64  `json:"exact_charge_count"`
	LegacyChargeCount      int64  `json:"legacy_charge_count"`
	MigrationEstimateCount int64  `json:"migration_estimate_count,omitempty"`
}

type LogStatFilter struct {
	Context           context.Context
	RequestId         string
	UpstreamRequestId string
	UserId            int
}

// logExactUserChargeCNY accepts string and numeric JSON without a float64 round trip.
// Invalid historical metadata must use the quota fallback, not become a free bill.
func logExactUserChargeCNY(other string) (decimal.Decimal, bool) {
	var metadata struct {
		UserChargeCNY json.RawMessage `json:"user_charge_cny"`
	}
	if err := common.UnmarshalJsonStr(other, &metadata); err != nil {
		return decimal.Zero, false
	}
	value := metadata.UserChargeCNY
	switch common.GetJsonType(value) {
	case "string":
		var text string
		if err := common.Unmarshal(value, &text); err != nil {
			return decimal.Zero, false
		}
		value = []byte(text)
	case "number":
	default:
		return decimal.Zero, false
	}
	amount, err := decimal.NewFromString(string(value))
	return amount, err == nil && !amount.IsNegative()
}

// SumUsedQuota is a consumption summary, not a sum of topups/refunds/audit events.
// Type 0 includes only consumption; an explicit non-consumption type returns zero.
// Monetary totals follow the selected date range; RPM/TPM remain live 60s metrics.
func SumUsedQuota(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string, filters ...LogStatFilter) (stat Stat, err error) {
	stat.UserChargeCNY = "0"
	ctx := context.Background()
	for _, filter := range filters {
		if filter.Context != nil {
			ctx = filter.Context
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx := LOG_DB.WithContext(ctx).Table("logs").Where("type = ?", LogTypeConsume)
	if logType != LogTypeUnknown {
		tx = tx.Where("type = ?", logType)
	}
	if tx, err = applyLogUsernameFilter(tx, "username", username); err != nil {
		return stat, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "model_name", modelName); err != nil {
		return stat, err
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
	}
	if channel != 0 {
		tx = tx.Where("channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where(logGroupCol+" = ?", group)
	}
	for _, filter := range filters {
		if filter.RequestId != "" {
			tx = tx.Where("request_id = ?", filter.RequestId)
		}
		if filter.UpstreamRequestId != "" {
			tx = tx.Where("upstream_request_id = ?", filter.UpstreamRequestId)
		}
		if filter.UserId != 0 {
			tx = tx.Where("user_id = ?", filter.UserId)
		}
	}
	rpmTpmQuery := tx.Session(&gorm.Session{}).
		Select("count(*) rpm, COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0) tpm").
		Where("COALESCE(request_id, '') NOT LIKE ?", consoleMigrationPrefix+"%").
		Where("created_at >= ?", time.Now().Add(-60*time.Second).Unix())
	tx = tx.Session(&gorm.Session{})
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if err = rpmTpmQuery.Scan(&stat).Error; err != nil {
		return stat, err
	}

	// Project raw JSON scalars so numeric amounts never pass through SQL floats.
	// PostgreSQL <16 cannot safely cast malformed text to JSON without installing
	// a function, so it retains a streaming compatibility path under the deadline.
	var amountSQL string
	var estimateSQL string
	switch common.LogDatabaseType() {
	case common.DatabaseTypeSQLite:
		amountSQL = "CASE WHEN json_valid(other) THEN CASE WHEN json_type(other) = 'object' THEN other -> '$.user_charge_cny' END END"
		estimateSQL = "CASE WHEN json_valid(other) THEN CASE WHEN json_type(other) = 'object' THEN other -> '$.migration_estimated_charge_cny' END END"
	case common.DatabaseTypeMySQL:
		amountSQL = "CASE WHEN JSON_VALID(other) THEN CAST(JSON_EXTRACT(other, '$.user_charge_cny') AS CHAR) END"
		estimateSQL = "CASE WHEN JSON_VALID(other) THEN CAST(JSON_EXTRACT(other, '$.migration_estimated_charge_cny') AS CHAR) END"
	case common.DatabaseTypePostgreSQL:
		var version string
		if err = LOG_DB.WithContext(ctx).Raw("SELECT current_setting('server_version_num')").Scan(&version).Error; err != nil {
			return stat, err
		}
		versionNum, parseErr := strconv.Atoi(version)
		if parseErr != nil {
			return stat, parseErr
		}
		if versionNum >= 160000 {
			amountSQL = "CASE WHEN pg_input_is_valid(other, 'json') THEN (other::json -> 'user_charge_cny')::text END"
			estimateSQL = "CASE WHEN pg_input_is_valid(other, 'json') THEN (other::json -> 'migration_estimated_charge_cny')::text END"
		}
	case common.DatabaseTypeClickHouse:
		amountSQL = "CASE WHEN isValidJSON(other) THEN JSONExtractRaw(other, 'user_charge_cny') END"
	}
	grouped := amountSQL != ""
	if grouped {
		if estimateSQL != "" {
			estimateSQL = "CASE WHEN request_id LIKE 'migration:%' THEN " + estimateSQL + " END"
		} else {
			estimateSQL = "NULL"
		}
		tx = tx.Select("COALESCE(sum(quota), 0) quota, count(*) charge_count, " + amountSQL + " AS charge_amount, " + estimateSQL + " AS estimate_amount").Group("charge_amount, estimate_amount")
	} else {
		tx = tx.Select("quota, 1 AS charge_count, other AS charge_amount, NULL AS estimate_amount")
	}
	rows, err := tx.Rows()
	if err != nil {
		return stat, err
	}
	defer rows.Close()
	total, legacyQuota := decimal.Zero, decimal.Zero
	var localEstimateCount int64
	for rows.Next() {
		var quota, count int64
		var rawAmount, rawEstimate *string
		if err = rows.Scan(&quota, &count, &rawAmount, &rawEstimate); err != nil {
			return stat, err
		}
		stat.Quota += int(quota)
		metadata := ""
		if rawAmount != nil {
			if grouped {
				metadata = `{"user_charge_cny":` + *rawAmount + `}`
			} else {
				metadata = *rawAmount
			}
		}
		if amount, exact := logExactUserChargeCNY(metadata); exact {
			total = total.Add(amount.Mul(decimal.NewFromInt(count)))
			stat.ExactChargeCount += count
		} else {
			stat.LegacyChargeCount += count
			var estimate json.RawMessage
			if rawEstimate != nil {
				estimate = json.RawMessage(*rawEstimate)
			} else if !grouped {
				estimate = accountOverviewMetadata(metadata)["migration_estimated_charge_cny"]
			}
			if amount, ok := accountOverviewAmount(estimate); ok {
				stat.MigrationEstimateCount += count
				total = total.Add(amount.Mul(decimal.NewFromInt(count)))
			} else {
				localEstimateCount += count
				legacyQuota = legacyQuota.Add(decimal.NewFromInt(quota))
			}
		}
	}
	if err = rows.Err(); err != nil {
		return stat, err
	}
	if localEstimateCount > 0 {
		quotaPerUnit, fx := common.QuotaPerUnit, operation_setting.USDExchangeRate
		if quotaPerUnit <= 0 || fx <= 0 || math.IsNaN(quotaPerUnit) || math.IsInf(quotaPerUnit, 0) || math.IsNaN(fx) || math.IsInf(fx, 0) {
			return stat, errors.New("invalid legacy quota currency conversion")
		}
		total = total.Add(legacyQuota.Mul(decimal.NewFromFloat(fx)).Div(decimal.NewFromFloat(quotaPerUnit)))
	}
	stat.UserChargeCNY = total.String()
	return stat, nil
}

func SumUsedToken(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string) (token int) {
	tx := LOG_DB.Table("logs").Select("COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0)")
	if username != "" {
		tx = tx.Where("username = ?", username)
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if modelName != "" {
		tx = tx.Where("model_name = ?", modelName)
	}
	tx.Where("type = ?", LogTypeConsume).Scan(&token)
	return token
}

func CountOldLog(ctx context.Context, targetTimestamp int64) (int64, error) {
	var total int64
	if err := LOG_DB.WithContext(ctx).Model(&Log{}).Where("created_at < ?", targetTimestamp).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

func DeleteOldLogBatch(ctx context.Context, targetTimestamp int64, limit int) (int64, error) {
	if limit <= 0 {
		limit = 100
	}
	if nil != ctx.Err() {
		return 0, ctx.Err()
	}

	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		// ClickHouse DELETE is a heavy mutation that rewrites data parts, so
		// per-batch mutations would be pathologically slow. Remove all matching
		// rows in a single synchronous mutation regardless of limit; the reported
		// count lets the caller's progress loop complete in one pass.
		total, err := CountOldLog(ctx, targetTimestamp)
		if err != nil {
			return 0, err
		}
		if total == 0 {
			return 0, nil
		}
		if err := LOG_DB.WithContext(ctx).Exec(
			"ALTER TABLE logs DELETE WHERE created_at < ? SETTINGS mutations_sync = 1",
			targetTimestamp,
		).Error; err != nil {
			return 0, err
		}
		return total, nil
	}

	result := LOG_DB.WithContext(ctx).Where("created_at < ?", targetTimestamp).Limit(limit).Delete(&Log{})
	if nil != result.Error {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}
