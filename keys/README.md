# Bundle signing key

`sk8s-builder.pub` is the public key of **your** EU builder. Deploys only
accept bundles whose `SHA256SUMS` is signed with the matching private key.

Make a key pair once, on the builder (or offline):

```bash
openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-384 -out sk8s-builder.key
openssl pkey -in sk8s-builder.key -pubout > keys/sk8s-builder.pub
```

Commit `keys/sk8s-builder.pub`. Keep `sk8s-builder.key` off this repository:
store it as the GitHub secret `SK8S_SIGNING_KEY` (bundle workflow) or in your
password manager. `.gitignore` refuses `keys/*.key` and `keys/*.pem`.
