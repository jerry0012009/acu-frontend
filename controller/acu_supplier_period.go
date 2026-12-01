package controller

import (
	"errors"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

func supplierPeriod(c *gin.Context, now time.Time) (int, time.Time, time.Time, error) {
	start, end := c.Query("start"), c.Query("end")
	if !c.Request.URL.Query().Has("start") && !c.Request.URL.Query().Has("end") {
		days, err := strconv.Atoi(c.DefaultQuery("days", "7"))
		if err == nil && (days == 7 || days == 30) {
			return days, time.Time{}, time.Time{}, nil
		}
		return 0, time.Time{}, time.Time{}, errors.New("Range must be 7 or 30 days")
	}
	since, startErr := time.Parse(time.DateOnly, start)
	last, endErr := time.Parse(time.DateOnly, end)
	today := now.UTC().Truncate(24 * time.Hour)
	if startErr != nil || endErr != nil || last.Before(since) || since.After(today) || last.After(since.AddDate(0, 0, 89)) {
		return 0, time.Time{}, time.Time{}, errors.New("Select 1 to 90 complete UTC days; future dates are read up to today")
	}
	until := last.AddDate(0, 0, 1)
	if until.After(today) {
		until = today
	}
	return 7, since, until, nil
}
