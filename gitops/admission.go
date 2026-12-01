package gitops

import "github.com/IAPro-Community/IAPro-SDK/internal/admission"

func runAdmittedEffect(admit func(func() error) error, effect func() error) error {
	return admission.Run(ErrInvalidPlan, func(callback func(struct{}) error) error {
		return admit(func() error { return callback(struct{}{}) })
	}, func(struct{}) error {
		return effect()
	})
}
