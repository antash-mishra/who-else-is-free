# Repository layout

One repository for everything weif. Each app keeps its own dependencies and its own deploy.

| Folder          | What                              | Deploys to                          | Status          |
| --------------- | --------------------------------- | ----------------------------------- | --------------- |
| `server/`       | Go API, chat, plan share pages    | Fly, on merges that change it       | Here            |
| `apps/admin/`   | Persona dashboard pages           | Fly, bundled into the server binary | Here            |
| `apps/website/` | weifapp.com                       | Cloudflare Worker `weif`            | Planned, step 2 |
| `apps/mobile/`  | Expo app                          | EAS and the stores                  | Planned, step 3 |
| repository root | Expo app (`src/`, `package.json`) | EAS and the stores                  | Until step 3    |

There are no npm workspaces: the apps share no code yet, and hoisted dependencies cause trouble with
Metro and `patch-package`. Add a `packages/` folder when two apps need the same code.

## How the server bundles the dashboard

Go can only embed files from its own module, so `apps/admin` is a small Go module (`embed.go`) that
`server/go.mod` points to with a `replace`. `cd server && go run .` and `go test ./...` work as usual.

The server image needs both folders, so it is built from the repository root:

```sh
fly deploy --config server/fly.toml
```

`cd server && fly deploy` fails. `.dockerignore` lets only `server/` and `apps/admin/` into the build.
The deploy workflow runs when either changes, or by hand.

## Step 2: the website

1. Agree with its authors that the code becomes public: this repository is public, the website's is not.
2. Copy the current files into `apps/website/`, without the private history. Leave out the unused Fly
   and nginx files.
3. Connect this repository to the Cloudflare Worker `weif`, with `apps/website` as its root folder and
   `apps/website/**` as its watch path. The addresses, DNS and mail records stay as they are.
4. Keep Metro, ESLint and Prettier at the root from picking up its files where they conflict.
5. Check `/`, `/privacy`, `/support`, a `/p/` plan link and the `/.well-known/` files, then archive the
   old repository.

## Step 3: the Expo app

Move it right after a store release, once open branches are merged, because it touches nearly every path.

1. Move `src/`, `assets/`, `modules/`, `patches/`, `plugins/`, `scripts/`, the app entry files and the
   JavaScript config files into `apps/mobile/`.
2. Point the `Android Release` workflow and EAS at the new folder. Keep the slug, project ID and bundle
   identifiers.
3. Move the local files Git ignores: `ios/`, `android/`, Firebase config and `.env`.
4. Update the paths in `AGENTS.md`, `CLAUDE.md`, the docs and the project skills.
5. Build both platforms and smoke-test a release build before merging.
