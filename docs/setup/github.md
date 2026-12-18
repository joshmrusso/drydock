# GitHub setup (task 0001-02)

This is a one-time checklist for the owner. Drydock talks to GitHub as a **GitHub App** owned by
the owner's personal account (spec C9.2). PRs are authored by the App, which lets the owner approve
them under the `main-protection` ruleset (C9.3).

Nothing in Drydock calls GitHub as the App until M2. Only `drydock doctor` checks this setup
before then.

## 1. Repository

- [x] The repo `drydock` exists on the personal account and is **public** (see the 2026-12-17
  status).
- [x] Secret scanning and push protection are enabled.
- [x] The `main-protection` ruleset requires the `ci` check and a code-owner review, and gives the
  owner a **pull request only** bypass. C9.3 also asks for blocked deletion and force pushes and
  "dismiss stale approvals": confirm those are on.
- [x] `.github/CODEOWNERS` covers the hard-protected set (C9.4).
- [ ] Fork PR workflow approval: require it for **all outside contributors**.
- [ ] Dependabot alerts.

## 2. Create the GitHub App

Go to Settings → Developer settings → GitHub Apps → **New GitHub App**.

| Field | Value |
|---|---|
| GitHub App name | any free name (app names are unique across GitHub); PRs show it as `<slug>[bot]` |
| Homepage URL | the repo URL |
| Callback URL, Setup URL | blank |
| Expire user authorization tokens, request user authorization (OAuth) during installation, enable Device Flow | off: Drydock acts only as the App, never on behalf of a user |
| Webhook → Active | **off**: Drydock polls for now, so there is no endpoint or webhook secret |
| Where can this GitHub App be installed? | **Only on this account** |

**Repository permissions.** Leave everything else at *No access*.

| Permission | Access | Used for |
|---|---|---|
| Contents | Read and write | pushing task branches |
| Pull requests | Read and write | opening and updating PRs |
| Commit statuses | Read and write | `drydock/checks`, `drydock/review` |
| Checks | Read and write | check runs |
| Metadata | Read-only | required, added automatically |

**These stay off on purpose:**

- **Administration:** the App can't change rulesets or repo settings.
- **Workflows:** GitHub rejects any push from the App that changes `.github/workflows/**`. That
  gives a second guard on a hard-protected path.
- **Account and organization permissions, and event subscriptions:** none.

Changing an App's permissions later means re-approving the installation, which is why the full
C9.2 set is granted up front.

## 3. Key and installation

1. Note the **App ID** on the App's settings page.
2. **Generate a private key.** Move the downloaded `.pem` file onto the host that runs Drydock:

   ```sh
   install -m 600 /path/to/downloaded.pem ~/.config/drydock/github-app.pem
   ```

   The key must stay outside every repo and every container mount. Never commit it, paste it or
   copy it into a dev container. You can age-encrypt it at rest if you like. Delete the downloaded
   copy afterwards.
3. **Install the App:** choose **Only select repositories → `drydock`**. The **installation ID** is
   the number at the end of the installation page's URL (`.../settings/installations/<id>`).

## 4. Tell Drydock where to find it

Until M2, `drydock doctor` reads these from the environment. On the host, set them in your shell
profile or in a file you source:

| Variable | Value |
|---|---|
| `DRYDOCK_GITHUB_APP_ID` | the App ID (a positive integer) |
| `DRYDOCK_GITHUB_INSTALLATION_ID` | the installation ID (a positive integer) |
| `DRYDOCK_GITHUB_APP_KEY` | optional: the key's absolute path. The default is `~/.config/drydock/github-app.pem` |

The IDs are not secrets. Only the key is.

M2 adds a `github:` section to the global `~/.config/drydock/config.yaml`, with the environment
variables taking precedence over it:

```yaml
github:
  app_id: 123456
  installation_id: 7890
  private_key: ~/.config/drydock/github-app.pem
```

## 5. Verify

```sh
drydock doctor
```

The GitHub App check should report `key ... (0600), app <id>, installation <id>`. It checks the key
file's mode, size and location, but never reads the key.

## Later (M2+)

- Add `drydock/checks` and `drydock/review` as required status checks in `main-protection`, with
  the Drydock App as their source (C9.3).
- Once the App authors PRs, the owner approves them normally, and the `BLOCKED / REVIEW_REQUIRED`
  plus owner-bypass routine for owner-authored PRs goes away.
