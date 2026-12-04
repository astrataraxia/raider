# Raider

- Before finishing, run:
  - `dotnet test --filter "FullyQualifiedName!~Playwright"`
  - `dotnet format --verify-no-changes`
  - `dotnet build --no-restore -warnaserror`
- Do not call external APIs in automated tests or log credentials.
