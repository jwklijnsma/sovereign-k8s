import { Label } from "@patternfly/react-core";
import { CheckCircleIcon, ExclamationCircleIcon, ExclamationTriangleIcon, InProgressIcon, InfoCircleIcon } from "@patternfly/react-icons";
import { tone } from "../util";

// One status look everywhere: OpenShift-style icon + text, colour by meaning.
export function StatusLabel({ status }: { status?: string }) {
  const s = status || "Unknown";
  const t = tone(s);
  const icon = t === "success" ? <CheckCircleIcon /> : t === "danger" ? <ExclamationCircleIcon />
    : t === "warning" ? (/Warning/.test(s) ? <ExclamationTriangleIcon /> : <InProgressIcon />) : <InfoCircleIcon />;
  return <Label isCompact status={t === "custom" ? undefined : t} color={t === "custom" ? "grey" : undefined} icon={t === "custom" ? icon : undefined}>{s}</Label>;
}
