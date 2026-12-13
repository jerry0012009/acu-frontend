package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const financeJobTTL = 10 * time.Minute

type financeJob struct {
	id, status, filename string
	owner                int
	filter               model.FinanceReportFilter
	expires              time.Time
	pdf                  []byte
}

// PDF export is read-only. Keep one running query and a small, short-lived
// download cache in the HTTP process, independent of the system-task ledger.
var financeJobs = struct {
	sync.Mutex
	jobs map[string]*financeJob
}{jobs: make(map[string]*financeJob)}

func financeReportFilter(scope, start, end string) (model.FinanceReportFilter, error) {
	if scope == "" {
		scope = "all"
	}
	filter := model.FinanceReportFilter{Scope: scope}
	switch scope {
	case "all", "enabled", "consumed":
	default:
		return filter, errors.New("invalid report scope")
	}
	if start != "" {
		date, err := time.ParseInLocation(time.DateOnly, start, service.FinanceReportZone)
		if err != nil || date.Year() < 1 {
			return filter, errors.New("invalid start date")
		}
		filter.Start = date.Unix()
	}
	if end != "" {
		date, err := time.ParseInLocation(time.DateOnly, end, service.FinanceReportZone)
		if err != nil || date.Year() < 1 {
			return filter, errors.New("invalid end date")
		}
		filter.End = date.AddDate(0, 0, 1).Unix()
	}
	if filter.Start != 0 && filter.End != 0 && filter.Start >= filter.End {
		return filter, errors.New("start date must be on or before end date")
	}
	return filter, nil
}

func StartACUFinanceReport(c *gin.Context) {
	// This operation creates only an in-memory download job. The Root audit
	// middleware must not insert a management event into the financial logs.
	common.SetContextKey(c, constant.ContextKeyAuditLogged, true)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
	var input struct {
		Scope string `json:"scope"`
		Start string `json:"start"`
		End   string `json:"end"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false})
		return
	}
	filter, err := financeReportFilter(input.Scope, input.Start, input.End)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false})
		return
	}
	owner := c.GetInt("id")
	now := time.Now()
	financeJobs.Lock()
	for id, job := range financeJobs.jobs {
		if !job.expires.IsZero() && !job.expires.After(now) {
			delete(financeJobs.jobs, id)
		}
	}
	for _, job := range financeJobs.jobs {
		if job.status != "generating" {
			continue
		}
		data := gin.H{"id": job.id, "status": job.status}
		financeJobs.Unlock()
		if job.owner == owner && job.filter == filter {
			c.JSON(http.StatusAccepted, gin.H{"success": true, "data": data})
			return
		}
		c.JSON(http.StatusTooManyRequests, gin.H{"success": false})
		return
	}
	if len(financeJobs.jobs) >= 4 {
		var oldest *financeJob
		for _, job := range financeJobs.jobs {
			if oldest == nil || job.expires.Before(oldest.expires) {
				oldest = job
			}
		}
		delete(financeJobs.jobs, oldest.id)
	}
	job := &financeJob{
		id: common.GetUUID(), status: "generating", owner: owner, filter: filter,
		filename: fmt.Sprintf("acu-user-finance-%s-%s.pdf", filter.Scope, now.In(service.FinanceReportZone).Format(time.DateOnly)),
	}
	financeJobs.jobs[job.id] = job
	financeJobs.Unlock()
	go runFinanceJob(job)
	c.JSON(http.StatusAccepted, gin.H{"success": true, "data": gin.H{"id": job.id, "status": "generating"}})
}

func runFinanceJob(job *financeJob) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute+30*time.Second)
	defer cancel()
	pdf, err := service.GenerateFinanceReport(ctx, job.filter)
	financeJobs.Lock()
	job.expires = time.Now().Add(financeJobTTL)
	job.status = "ready"
	job.pdf = pdf
	if err != nil {
		job.status = "failed"
		common.SysLog("ACU finance report failed: " + err.Error())
	}
	financeJobs.Unlock()
	time.AfterFunc(financeJobTTL, func() {
		financeJobs.Lock()
		delete(financeJobs.jobs, job.id)
		financeJobs.Unlock()
	})
}

func GetACUFinanceReport(c *gin.Context) {
	financeJobs.Lock()
	job := financeJobs.jobs[c.Param("id")]
	if job == nil || job.owner != c.GetInt("id") || (!job.expires.IsZero() && !job.expires.After(time.Now())) {
		financeJobs.Unlock()
		c.JSON(http.StatusNotFound, gin.H{"success": false})
		return
	}
	status, id, filename, pdf := job.status, job.id, job.filename, job.pdf
	financeJobs.Unlock()
	if c.Query("download") != "1" {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"id": id, "status": status, "filename": filename}})
		return
	}
	if status != "ready" {
		c.JSON(http.StatusConflict, gin.H{"success": false})
		return
	}
	c.Header("Content-Disposition", `attachment; filename="`+filename+`"`)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "application/pdf", pdf)
}
