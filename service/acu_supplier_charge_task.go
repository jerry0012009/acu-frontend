package service

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

func supplierChargeOption(key string) bool {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.OptionMap[key] == "true"
}

type supplierChargeTask struct{}

func (supplierChargeTask) Type() string { return "acu_supplier_charge_daily" }
func (supplierChargeTask) Enabled() bool {
	return model.DB != nil && model.DB.Dialector.Name() == "postgres" && supplierChargeOption("ACUSupplierChargeWorker")
}
func (supplierChargeTask) Interval() time.Duration { return time.Minute }
func (supplierChargeTask) NewPayload() any         { return struct{}{} }
func (supplierChargeTask) Run(ctx context.Context, task *model.SystemTask, runner string) {
	days := 0
	for ; days < 6; days++ {
		worked, err := model.RefreshACUSupplierChargeDay(ctx)
		if err != nil {
			failSystemTask(task, runner, err)
			return
		}
		if !worked {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(300 * time.Millisecond):
		}
	}
	if err := model.FinishSystemTask(task.TaskID, runner, model.SystemTaskStatusSucceeded, map[string]int{"days": days}, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
}

func init() { RegisterSystemTaskHandler(supplierChargeTask{}) }
