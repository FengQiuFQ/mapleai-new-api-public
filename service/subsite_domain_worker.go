package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
	"golang.org/x/sync/errgroup"
)

const subsiteDomainRecheckTaskType = "subsite_domain_recheck"

type subsiteDomainRecheckResult struct {
	Checked     int `json:"checked"`
	Invalidated int `json:"invalidated"`
}

type subsiteDomainRechecker struct {
	resolver     SubsiteDNSResolver
	https        func(context.Context, SubsiteDNSResolver, string) error
	managedDNS   func(context.Context, model.SubsiteDomain, string) error
	managedHTTPS func(context.Context, SubsiteDNSResolver, string, int) error
}

// An independent probe budget expires the proof, while cancellation of the
// task/lease stops the worker without treating unperformed probes as failures.
func (checker subsiteDomainRechecker) recheck(ctx context.Context, proof model.SubsiteDomain, target string) (bool, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	kind := ""
	if proof.Managed {
		if checker.managedDNS == nil || checker.managedDNS(probeCtx, proof, target) != nil {
			kind = "dns"
		} else if checker.managedHTTPS == nil || checker.managedHTTPS(probeCtx, checker.resolver, proof.Domain, proof.SubsiteID) != nil {
			kind = "https"
		}
	} else if ok, err := VerifySubsiteDomainDNS(probeCtx, checker.resolver, proof.Domain, proof.VerifyToken); err != nil || !ok {
		kind = "dns"
	} else if ok, err := CheckSubsiteDomainCNAME(probeCtx, checker.resolver, proof.Domain, target); err != nil || !ok {
		kind = "cname"
	} else if err := checker.https(probeCtx, checker.resolver, proof.Domain); err != nil {
		kind = "https"
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if kind == "" {
		return false, nil
	}
	return model.InvalidateSubsiteDomainProofIfCurrent(ctx, proof, kind)
}

func recheckActiveSubsiteDomains(ctx context.Context, target string, checker subsiteDomainRechecker, report func(subsiteDomainRecheckResult) error) (subsiteDomainRecheckResult, error) {
	result := subsiteDomainRecheckResult{}
	if _, err := NormalizeSubsiteDomain(target); err != nil {
		return result, errors.New("subsite domain routing target is not configured")
	}
	lastID := 0
	for {
		var domains []model.SubsiteDomain
		err := model.DB.WithContext(ctx).Model(&model.SubsiteDomain{}).
			Joins("JOIN subsites ON subsites.id = subsite_domains.subsite_id").
			Where("subsite_domains.status = ? AND subsites.status = ? AND subsite_domains.id > ?", model.SubsiteActive, model.SubsiteActive, lastID).
			Select("subsite_domains.*").Order("subsite_domains.id").Limit(100).Find(&domains).Error
		if err != nil {
			return result, err
		}
		if len(domains) == 0 {
			return result, ctx.Err()
		}
		changed := make([]bool, len(domains))
		group, workCtx := errgroup.WithContext(ctx)
		group.SetLimit(4)
		for i, domain := range domains {
			group.Go(func() error {
				if err := workCtx.Err(); err != nil {
					return err
				}
				var err error
				changed[i], err = checker.recheck(workCtx, domain, target)
				return err
			})
		}
		if err := group.Wait(); err != nil {
			return result, err
		}
		result.Checked += len(domains)
		for _, invalidated := range changed {
			if invalidated {
				result.Invalidated++
			}
		}
		if report != nil {
			if err := report(result); err != nil {
				return result, err
			}
		}
		lastID = domains[len(domains)-1].ID
	}
}

type subsiteDomainRecheckHandler struct{}

func (subsiteDomainRecheckHandler) Type() string { return subsiteDomainRecheckTaskType }
func (subsiteDomainRecheckHandler) Enabled() bool {
	_, err := NormalizeSubsiteDomain(strings.TrimSpace(os.Getenv("SUBSITE_CNAME_TARGET")))
	return err == nil
}
func (subsiteDomainRecheckHandler) Interval() time.Duration { return 15 * time.Minute }
func (subsiteDomainRecheckHandler) NewPayload() any         { return nil }
func (subsiteDomainRecheckHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	result, err := recheckActiveSubsiteDomains(ctx, strings.TrimSpace(os.Getenv("SUBSITE_CNAME_TARGET")), subsiteDomainRechecker{https: CheckSubsiteDomainHTTPS, managedDNS: verifyManagedSubsiteDNS, managedHTTPS: CheckManagedSubsiteDomainHTTPS}, func(result subsiteDomainRecheckResult) error {
		return model.UpdateSystemTaskState(task.TaskID, runnerID, result)
	})
	if err != nil {
		failSystemTask(task, runnerID, err)
		return
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, result, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
}

func init() {
	RegisterSystemTaskHandler(subsiteDomainRecheckHandler{})
}
