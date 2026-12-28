## Summary
<!-- Briefly describe what this PR changes and why. -->

## Related Issue / Story
Closes #

## Type of Change
- [ ] Feature
- [ ] Bug fix
- [ ] Refactor / clean code
- [ ] Documentation / ADR
- [ ] CI/CD / Infrastructure

## Checklist
- [ ] Follows Clean Architecture boundaries (no cross-service `internal/` imports)
- [ ] Added or updated unit tests (`go test -race ./...`)
- [ ] Structured Zap logging includes `request_id` where applicable
- [ ] Protobuf / API docs updated if contracts changed
- [ ] `docker compose config` passes cleanly
