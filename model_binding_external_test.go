package droids_test

import "github.com/akonwi/droids"

func resolvedTestModel(providers droids.Providers, selector string) droids.Model {
	model, err := providers.Resolve(selector)
	if err != nil {
		panic(err)
	}
	return model
}
