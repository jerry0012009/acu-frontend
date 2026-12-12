package controller

import (
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type labeledAdminUser struct {
	*model.User
	LabelGroup string `json:"label_group,omitempty"`
}

func labeledAdminUsers(users []*model.User) ([]labeledAdminUser, error) {
	groups, err := model.GetUserLabelGroups()
	if err != nil {
		return nil, err
	}
	items := make([]labeledAdminUser, len(users))
	for i, user := range users {
		items[i] = labeledAdminUser{User: user, LabelGroup: groups.LabelFor(user)}
	}
	return items, nil
}

func GetUserLabelGroups(c *gin.Context) {
	groups, err := model.GetUserLabelGroups()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, groups.Names)
}

func ChangeUserLabelGroup(c *gin.Context) {
	var request struct {
		Previous string  `json:"previous"`
		Name     *string `json:"name"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil || request.Name == nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if err := model.ChangeUserLabelGroup(request.Previous, *request.Name); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func AssignUserLabelGroup(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	var request struct {
		Name *string `json:"name"`
	}
	if err != nil || id <= 0 || common.DecodeJson(c.Request.Body, &request) != nil || request.Name == nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if err := model.AssignUserLabelGroup(id, c.GetInt("role"), *request.Name); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}
