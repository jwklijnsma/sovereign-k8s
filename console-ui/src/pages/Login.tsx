import { useState } from "react";
import { ActionGroup, Alert, Button, Divider, Form, FormGroup, FormHelperText, HelperText, HelperTextItem, Login as PfLogin, LoginFooter, LoginHeader, LoginMainBody, LoginMainHeader, TextArea } from "@patternfly/react-core";
import { api } from "../api";
import { useApp } from "../state";
import { EuBadge } from "../components/Shell";

export function Login({ returnTo, onLoggedIn }: { returnTo: string; onLoggedIn: () => void }) {
  const { config } = useApp();
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const then = returnTo && returnTo !== "#/login" ? returnTo : "#/overview";
  const tokenLogin = async () => {
    setBusy(true); setErr("");
    try { await api("/auth/token", { method: "POST", body: { token: token.trim() } }); onLoggedIn(); location.hash = then; }
    catch (e: any) { setErr(e.status === 401 || e.status === 403 ? "This token was not accepted." : e.message); setBusy(false); }
  };
  return (
    <PfLogin className="sk8s-login"
      header={<LoginHeader headerBrand={
        <div className="sk8s-login-brand"><img src="./favicon.svg" alt="" width={56} height={56} /><span>sovereign<b>-k8s</b></span></div>} />}
      footer={<LoginFooter><p className="sk8s-login-text">
        Kubernetes on your own Proxmox VE, fully offline. Every image is built from source in the EU, signed,
        and checked before it runs. Access is plain Kubernetes RBAC.</p></LoginFooter>}>
        <LoginMainHeader title={`Log in to ${config.clusterName || "sovereign-k8s"}`} subtitle="Kubernetes on Proxmox VE, built in Europe" />
        <LoginMainBody>
          <div className="pf-v6-u-mb-lg"><EuBadge /></div>
          {config.sso && (
            <Button component="a" href={`/auth/login?then=${encodeURIComponent("/" + then)}`} variant="primary" isBlock size="lg">
              Log in with single sign-on
            </Button>
          )}
          {config.sso && config.tokenLogin && <Divider className="sk8s-login-or" />}
          {config.tokenLogin && (
            <Form onSubmit={(e) => { e.preventDefault(); tokenLogin(); }}>
              {err && <Alert variant="danger" isInline isPlain title={err} />}
              <FormGroup label={config.sso ? "Or log in with a token" : "API token"} fieldId="tok">
                <TextArea id="tok" value={token} onChange={(_e, v) => setToken(v)} rows={4} className="sk8s-mono" resizeOrientation="vertical"
                  placeholder="Bearer token (kubectl create token …)" />
                <FormHelperText><HelperText><HelperTextItem>A service-account token or an ID token. It stays in an encrypted, HTTP-only cookie.</HelperTextItem></HelperText></FormHelperText>
              </FormGroup>
              <ActionGroup>
                <Button type="submit" variant={config.sso ? "secondary" : "primary"} isBlock isLoading={busy} isDisabled={busy || !token.trim()}>Log in with token</Button>
              </ActionGroup>
            </Form>
          )}
        </LoginMainBody>
    </PfLogin>
  );
}
