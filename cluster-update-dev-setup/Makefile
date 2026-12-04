.PHONY: test dev-deploy image publish cli

## test: vet and unit tests
test:
	go vet ./...
	go test ./...

## dev-deploy: apply the deploy YAML and build in the cluster from the working tree (needs oc login)
dev-deploy:
	./hack/dev-deploy.sh

## image: build the app image locally with podman
image:
	./hack/build.sh

## publish: build and push the image to quay, print the pinnable digest (needs podman login)
publish:
	./hack/publish.sh

## cli: cross-compile the dev-setup installer for linux and mac into ./dist
cli:
	./hack/build-cli.sh
