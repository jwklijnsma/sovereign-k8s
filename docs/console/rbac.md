# Projects and RBAC

sovereign-k8s uses Kubernetes RBAC as it is and adds OpenShift's project workflow on top.

## Projects

A project is a namespace labelled `sk8s.io/project=true`. Users who may
`create projectrequests.sk8s.io` (ClusterRole **sk8s-self-provisioner**, given to every
logged-in user unless `identity.self_provisioning: false`) create one from **Projects →
Create Project**. The console then:

1. creates the namespace (Pod Security `restricted`),
2. binds the requester to the built-in **admin** role in it,
3. creates the **project template** from the ConfigMap `sk8s-console/project-template`:
   a ResourceQuota, a LimitRange and a NetworkPolicy that only lets in traffic from the same
   project and from the router. Parameters: `${PROJECT_NAME}`, `${PROJECT_DISPLAYNAME}`,
   `${PROJECT_DESCRIPTION}`, `${PROJECT_REQUESTING_USER}`.

Project admins may delete their own project (`delete projects.sk8s.io`, aggregated into
**admin** by ClusterRole `sk8s-project-admin`).

Change the template in `roles/addons/vars/main.yml` (`sk8s_project_template`) and run
`./sk8s.sh deploy addons`.

## Roles

| Role | Scope | Gives |
|------|-------|-------|
| `admin` | project | everything in the project, including access |
| `edit` | project | change workloads, no access management |
| `view` | project | read only (not secrets) |
| `sk8s-self-provisioner` | cluster | request projects |
| `sk8s-nodepool-admin` | cluster | scale NodePools and change autoscaling |
| `sk8s-nodepool-reader` | cluster | see NodePools and node replacements (asking for one: cluster admins) |
| `cluster-admin` | cluster | everything |

Grant project access in **Project access → Grant access** (user, group or service account;
admin, edit or view), or with `kubectl create rolebinding`.

## Only EU-built images

Four ValidatingAdmissionPolicies (`sk8s-eu-registry-only-pods`, `-workloads`, `-jobs`,
`-cronjobs`) reject any workload with an image from outside the cluster registry.
