package model

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const acuUsageHourBucket = "created_at - (created_at % 3600)"

// QuotaData 柱状图数据
type QuotaData struct {
	Id                  int    `json:"id"`
	UserID              int    `json:"user_id" gorm:"index"`
	Username            string `json:"username" gorm:"index:idx_qdt_model_user_name,priority:2;size:64;default:''"`
	ModelName           string `json:"model_name" gorm:"index:idx_qdt_model_user_name,priority:1;size:64;default:''"`
	CreatedAt           int64  `json:"created_at" gorm:"bigint;index:idx_qdt_created_at,priority:2"`
	UseGroup            string `json:"use_group" gorm:"index;size:64;default:''"`
	TokenID             int    `json:"token_id" gorm:"index;default:0"`
	ChannelID           int    `json:"channel_id" gorm:"index;default:0"`
	NodeName            string `json:"node_name" gorm:"index;size:64;default:''"`
	HistoricalTokenName string `json:"-" gorm:"size:64"`
	TokenUsed           int    `json:"token_used" gorm:"default:0"`
	Count               int    `json:"count" gorm:"default:0"`
	Quota               int    `json:"quota" gorm:"default:0"`
}

type QuotaDataLogParams struct {
	UserID    int
	Username  string
	ModelName string
	Quota     int
	CreatedAt int64
	TokenUsed int
	UseGroup  string
	TokenID   int
	ChannelID int
	NodeName  string
}

func UpdateQuotaData() {
	common.ConsoleWriters.RunPeriodic(time.Duration(common.DataExportInterval)*time.Minute, true, func() {
		if common.DataExportEnabled {
			common.SysLog("正在更新数据看板数据...")
			if err := SaveQuotaDataCache(); err != nil {
				common.SysError(fmt.Sprintf("failed to persist dashboard usage: %v", err))
			}
		}
	})
}

var CacheQuotaData = make(map[string]*QuotaData)
var CacheQuotaDataLock = sync.Mutex{}

func logQuotaDataCache(quotaData *QuotaData) {
	key := fmt.Sprintf("%d\x00%s\x00%s\x00%d\x00%s\x00%d\x00%d\x00%s",
		quotaData.UserID,
		quotaData.Username,
		quotaData.ModelName,
		quotaData.CreatedAt,
		quotaData.UseGroup,
		quotaData.TokenID,
		quotaData.ChannelID,
		quotaData.NodeName,
	)
	count := quotaData.Count
	quota := quotaData.Quota
	tokenUsed := quotaData.TokenUsed
	cachedQuotaData, ok := CacheQuotaData[key]
	if ok {
		cachedQuotaData.Count += count
		cachedQuotaData.Quota += quota
		cachedQuotaData.TokenUsed += tokenUsed
		quotaData = cachedQuotaData
	}
	CacheQuotaData[key] = quotaData
}

func LogQuotaData(params QuotaDataLogParams) {
	// 只精确到小时
	createdAt := params.CreatedAt - (params.CreatedAt % 3600)
	quotaData := &QuotaData{
		UserID:    params.UserID,
		Username:  params.Username,
		ModelName: params.ModelName,
		CreatedAt: createdAt,
		UseGroup:  params.UseGroup,
		TokenID:   params.TokenID,
		ChannelID: params.ChannelID,
		NodeName:  params.NodeName,
		Count:     1,
		Quota:     params.Quota,
		TokenUsed: params.TokenUsed,
	}

	CacheQuotaDataLock.Lock()
	defer CacheQuotaDataLock.Unlock()
	logQuotaDataCache(quotaData)
}

func SaveQuotaDataCache() error {
	CacheQuotaDataLock.Lock()
	defer CacheQuotaDataLock.Unlock()
	size := len(CacheQuotaData)
	// 如果缓存中有数据，就保存到数据库中
	// 1. 先查询数据库中是否有数据
	// 2. 如果有数据，就更新数据
	// 3. 如果没有数据，就插入数据
	var persistError error
	for key, quotaData := range CacheQuotaData {
		quotaDataDB := &QuotaData{}
		err := DB.Table("quota_data").
			Where("user_id = ? and username = ? and model_name = ? and created_at = ? and use_group = ? and token_id = ? and channel_id = ? and node_name = ?",
				quotaData.UserID, quotaData.Username, quotaData.ModelName, quotaData.CreatedAt, quotaData.UseGroup, quotaData.TokenID, quotaData.ChannelID, quotaData.NodeName).
			First(quotaDataDB).Error
		if err == nil {
			err = increaseQuotaData(quotaData)
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			err = DB.Table("quota_data").Create(quotaData).Error
		}
		if err != nil {
			persistError = errors.Join(persistError, err)
			continue
		}
		delete(CacheQuotaData, key)
	}
	common.SysLog(fmt.Sprintf("保存数据看板数据成功，共保存%d条数据", size-len(CacheQuotaData)))
	return persistError
}

func increaseQuotaData(quotaData *QuotaData) error {
	return DB.Table("quota_data").
		Where("user_id = ? and username = ? and model_name = ? and created_at = ? and use_group = ? and token_id = ? and channel_id = ? and node_name = ?",
			quotaData.UserID, quotaData.Username, quotaData.ModelName, quotaData.CreatedAt, quotaData.UseGroup, quotaData.TokenID, quotaData.ChannelID, quotaData.NodeName).
		Updates(map[string]interface{}{
			"count":      gorm.Expr("count + ?", quotaData.Count),
			"quota":      gorm.Expr("quota + ?", quotaData.Quota),
			"token_used": gorm.Expr("token_used + ?", quotaData.TokenUsed),
		}).Error
}

func GetQuotaDataByUsername(username string, startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	var user User
	err = DB.Select("id").Where("username = ?", username).Take(&user).Error
	if err == nil {
		return GetQuotaDataByUserId(user.Id, startTime, endTime)
	}
	if err != gorm.ErrRecordNotFound {
		return nil, err
	}
	err = quotaDataWithCurrentUsernames().
		Select("quota_data.user_id, quota_data.username, model_name, quota_data.created_at, sum(count) as count, sum(quota_data.quota) as quota, sum(token_used) as token_used").
		Where("usage_users.id IS NULL AND quota_data.username = ? AND quota_data.created_at BETWEEN ? AND ?", username, startTime, endTime).
		Group("quota_data.user_id, quota_data.username, model_name, quota_data.created_at").Find(&quotaData).Error
	return quotaData, err
}

const quotaDataCurrentUsername = "COALESCE(usage_users.username, quota_data.username)"

func quotaDataWithCurrentUsernames() *gorm.DB {
	return DB.Table("quota_data").Joins("LEFT JOIN users AS usage_users ON usage_users.id = quota_data.user_id AND usage_users.deleted_at IS NULL")
}

func GetQuotaDataByUserId(userId int, startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	var quotaDatas []*QuotaData
	// 从quota_data表中查询数据
	err = quotaDataWithCurrentUsernames().
		Select("quota_data.user_id, "+quotaDataCurrentUsername+" as username, model_name, quota_data.created_at, sum(count) as count, sum(quota_data.quota) as quota, sum(token_used) as token_used").
		Where("quota_data.user_id = ? AND quota_data.created_at BETWEEN ? AND ?", userId, startTime, endTime).
		Group("quota_data.user_id, " + quotaDataCurrentUsername + ", model_name, quota_data.created_at").
		Find(&quotaDatas).Error
	if err != nil {
		return nil, err
	}
	return appendACUQuotaData(quotaDatas, userId, startTime, endTime)
}

func GetQuotaDataGroupByUser(startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	var quotaDatas []*QuotaData
	err = quotaDataWithCurrentUsernames().
		Select(quotaDataCurrentUsername+" as username, quota_data.created_at, sum(count) as count, sum(quota_data.quota) as quota, sum(token_used) as token_used").
		Where("quota_data.created_at BETWEEN ? AND ?", startTime, endTime).
		Group(quotaDataCurrentUsername + ", quota_data.created_at").
		Find(&quotaDatas).Error
	if err != nil {
		return nil, err
	}
	return appendACUQuotaData(quotaDatas, 0, startTime, endTime)
}

func GetAllQuotaDates(startTime int64, endTime int64, username string) (quotaData []*QuotaData, err error) {
	if username != "" {
		return GetQuotaDataByUsername(username, startTime, endTime)
	}
	var quotaDatas []*QuotaData
	// 从quota_data表中查询数据
	// only select model_name, sum(count) as count, sum(quota) as quota, model_name, created_at from quota_data group by model_name, created_at;
	//err = DB.Table("quota_data").Where("created_at >= ? and created_at <= ?", startTime, endTime).Find(&quotaDatas).Error
	err = DB.Table("quota_data").Select("model_name, sum(count) as count, sum(quota) as quota, sum(token_used) as token_used, created_at").Where("created_at >= ? and created_at <= ?", startTime, endTime).Group("model_name, created_at").Find(&quotaDatas).Error
	if err != nil {
		return nil, err
	}
	return appendACUQuotaData(quotaDatas, 0, startTime, endTime)
}

// appendACUQuotaData keeps ACU usage visible in the existing dashboard data
// contract. ACU settlement already charges the wallet and token, so this is
// reporting-only and deliberately does not call any quota mutation path.
func appendACUQuotaData(quotaDatas []*QuotaData, userID int, startTime int64, endTime int64) ([]*QuotaData, error) {
	if !DB.Migrator().HasTable("acu_usage_finalizes") {
		return quotaDatas, nil
	}
	query := DB.Table("acu_usage_finalizes").
		Select("user_id, actual_model as model_name, "+acuUsageHourBucket+" as created_at, count(*) as count, sum(final_quota) as quota, sum(input_tokens + output_tokens) as token_used").
		Where("status = ? AND created_at >= ? AND created_at <= ?", ACUFinalizeStatusFinalized, startTime, endTime)
	if userID > 0 {
		query = query.Where("user_id = ?", userID)
	}

	var acuDatas []*QuotaData
	if err := query.Group("user_id, actual_model, " + acuUsageHourBucket).Find(&acuDatas).Error; err != nil {
		return nil, err
	}
	if len(acuDatas) == 0 {
		return quotaDatas, nil
	}
	if userID > 0 {
		user, err := GetUserById(userID, false)
		if err != nil {
			return nil, err
		}
		for _, item := range acuDatas {
			item.Username = user.Username
		}
	} else {
		userIDs := make([]int, 0, len(acuDatas))
		seen := make(map[int]struct{})
		for _, item := range acuDatas {
			if _, ok := seen[item.UserID]; ok {
				continue
			}
			seen[item.UserID] = struct{}{}
			userIDs = append(userIDs, item.UserID)
		}
		var users []User
		if err := DB.Select("id, username").Where("id IN ?", userIDs).Find(&users).Error; err != nil {
			return nil, err
		}
		names := make(map[int]string, len(users))
		for _, user := range users {
			names[user.Id] = user.Username
		}
		for _, item := range acuDatas {
			item.Username = names[item.UserID]
		}
	}
	return append(quotaDatas, acuDatas...), nil
}
