# Go SDK

- To add or change a client method, edit the source proto files. Use the [API instructions](../../api/AGENTS.md) to choose between `/api` and `cloud-go`.
- Leave updates to `VERSION` and generated clients to the release build. It generates clients in `services/` and `private/services/` from the published Go API. To change how clients are generated, edit [sdkgen-v2](../api-tools/sdkgen-v2/).
- For changes to handwritten SDK code, edit the relevant source files and tests. SDK configuration lives in `sdk.go` and `private/sdk.go`, and credential handling lives in `credentials/`. See the build, test, and local generation commands in [README.md](README.md).
