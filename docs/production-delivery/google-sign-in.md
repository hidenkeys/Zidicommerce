# Google sign-in

Configure the Google Cloud OAuth consent screen as External with the `openid`, `email`, and `profile` scopes. Create a Web application OAuth client. Set Authorized JavaScript origins to each Admin origin (scheme, hostname, and port), including localhost for development. No redirect URI or client secret is needed for this Google Identity Services ID-token flow.

Set `GOOGLE_OAUTH_CLIENT_ID` on the API service and restart it. An empty value disables the provider. A comma-separated list permits multiple client IDs as token audiences; the Admin button uses the first non-empty ID. Never configure a client secret in the Admin application.

Existing active users sign into their existing workspace and retain their role. Inactive accounts and accounts without active membership cannot bypass those restrictions. New users receive a viewer account without an organization and go to `/setup`; existing users without an organization also go there. Google sign-in does not replace existing password credentials.

The email must be verified by Google. Zoho-hosted addresses work when the user has created a Google account with that address and verified it. The API verifies signed tokens against Google's public keys and needs outbound HTTPS access to `www.googleapis.com`; the browser needs access to `accounts.google.com`. No live Google credentials are required by the automated tests.
