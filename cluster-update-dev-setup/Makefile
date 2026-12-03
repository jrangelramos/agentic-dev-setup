.PHONY: test dev-deploy

## test: vet and unit tests
test:
	go vet ./...
	go test ./...

## dev-deploy: apply the deploy YAML and build in the cluster from the working tree (needs oc login)
dev-deploy:
	./hack/dev-deploy.sh
