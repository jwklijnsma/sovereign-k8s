# Identity and login

Dex runs at `https://oauth.apps.<cluster>.<domain>` as the cluster's OAuth server, like the
OpenShift OAuth server. The API server checks the ID tokens itself
(`--authentication-config`): usernames are e-mail addresses, groups come from the identity
provider. Names starting with `system:` are refused.

The first admin is a Dex local user (`identity.admin_email`, password in
`.work/state/<cluster>/secrets/admin-password`) bound to `cluster-admin`.

## Add LDAP or Keycloak

Add Dex connectors in `cluster.yml` and run `./sk8s.sh deploy addons`:

```yaml
identity:
  connectors:
    - type: ldap
      id: ad
      name: Active Directory
      config:
        host: ldap.example.eu:636
        rootCA: /etc/dex/ldap-ca.crt
        bindDN: cn=svc-dex,ou=services,dc=example,dc=eu
        bindPW: "{{ vault_ldap_bind_password }}"
        userSearch:
          baseDN: ou=people,dc=example,dc=eu
          filter: "(objectClass=person)"
          username: sAMAccountName
          idAttr: DN
          emailAttr: mail
          nameAttr: displayName
        groupSearch:
          baseDN: ou=groups,dc=example,dc=eu
          filter: "(objectClass=group)"
          userMatchers: [{userAttr: DN, groupAttr: member}]
          nameAttr: cn
    - type: oidc
      id: keycloak
      name: Keycloak
      config:
        issuer: https://keycloak.example.eu/realms/staff
        clientID: sovereign-k8s
        clientSecret: "{{ vault_keycloak_secret }}"
        redirectURI: https://oauth.apps.lab.example.eu/callback
        insecureEnableGroups: true
        scopes: [openid, profile, email, groups]
```

Then give groups roles, for example cluster admins:

```bash
kubectl create clusterrolebinding platform-admins --clusterrole=cluster-admin --group=platform-admins
```

## kubectl with single sign-on

Dex has a public client `kubectl` (redirect `http://localhost:8000`). With the
[kubelogin](https://github.com/int128/kubelogin) plugin installed on your own machine:

```bash
kubectl config set-credentials sso --exec-api-version=client.authentication.k8s.io/v1 \
  --exec-command=kubectl --exec-arg=oidc-login --exec-arg=get-token \
  --exec-arg=--oidc-issuer-url=https://oauth.apps.lab.example.eu \
  --exec-arg=--oidc-client-id=kubectl --exec-arg=--certificate-authority=ca.crt
```

Or use **Copy login command** in the console's user menu for a short-lived token.
