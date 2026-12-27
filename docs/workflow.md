## NodeHealthCheck workflow

This is an overview about NHC's life cycle and workflow. This might be helpful
when debugging issues, since many steps can potentially fail. See also our
[troubleshooting guide](./troubleshooting.md).

### On NHC start

- various internal components are initialized
- RBAC configuration is updated for [role aggregation with remediators](./contributing.md#rbac-and-role-aggregation)
- the UI plugin is configured (on OKD / OpenShift only)

### When a NHC CR is created / updated / deleted, or an observed node's status condition changes

> **Note**
> In general, most of these steps also result in an update of the NHC status,
> and many steps also emit events. We skip mentioning this below.

- The API server and NHC will validate CRs BEFORE the create / update / delete request is persisted
- Additional validations are running when the CR is processed, which potentially results in a disabled NHC:
  - MachineHealthChecks exists (on OKD / OpenShift only)
  - The referenced remediation templates don't exist or are malformed (see [expected structure](./configuration.md#remediation-resources))
- Processing also stops when
  - the cluster is upgrading (on OKD / OpenShift only)
  - the NHC CR has pauseRequests
- Potentially existing remediation CRs are deleted for healthy nodes
- Processing stops when minHealthy check fails
- Unhealthy nodes are remediated:
  - if it's a control plane node, and there are ongoing remediations for other control plane nodes, remediation is skipped for that node
  - when storm recovery is active (triggered when healthy nodes < minHealthy and stormCooldownDuration is configured), creation of new remediations is blocked
  - if a remediation CR already exists:
    - in all cases, when it is older than 48 hours, a Prometheus metric is increased, which can be used for triggering an alert
    - when using escalating remediations:
      - and the timeout occurred
      - or the processing condition was set + a short amount of time elapsed:
        - set a timeout annotation the old remediation CR
        - create a new remediation CR for the next remediator, if any is left
  - if no remediation CR exits yet, NHC will create it, using the top level remediation template, or the first escalating remediation respectively

### Remediation providers responsibility

NHC automatically detects when a node has been deleted, or replaced by another
node with the same name, and cleans up the corresponding remediation CR. The
remediation provider **should not** delete the remediation CR itself.

However, if the remediator's remediation strategy involves **permanent node
deletion** (e.g. Machine Deletion Remediation), it must signal this to NHC by
setting a condition on the remediation CR:

- Set a condition of type `PermanentNodeDeletionExpected` with status `True`.

When this condition is present, NHC will wait until the remediator also sets the
`Succeeded` condition to `True` before deleting the orphaned remediation CR. For
remediators that do **not** set `PermanentNodeDeletionExpected`, NHC deletes the
CR immediately after the node disappears.

A replaced node is detected by comparing its UID with the
`remediation.medik8s.io/node-uid` annotation of the remediation CR. If the new
node is unhealthy as well, NHC creates a new remediation CR for it as soon as the
old one is gone. Finalizers on the old CR delay that. With escalating
remediations, NHC tries the next one when the timeout of the current remediation
is over, counted from the deletion of the old CR. If there is no next one, it
keeps waiting.

Remediators can set the following conditions on the remediation CR to
communicate remediation progress to NHC. The condition type constants are
available in
the [medik8s/common](https://github.com/medik8s/common/blob/main/pkg/conditions/conditions.go)
library:

| Condition Type                  | Purpose                                                              |
|---------------------------------|----------------------------------------------------------------------|
| `Processing`                    | Signal that remediation has started / is in progress / has finished  |
| `Succeeded`                     | Signal whether the remediation was successful or not                 |
| `PermanentNodeDeletionExpected` | Signal that the unhealthy node will be permanently deleted           |

### Special cases

#### Ignoring unhealthy node condition duration in case node condition changes during remediation

Sometimes the node status changes from one condition to another one during remediation, and both conditions are configured as unhealthy.
E.g. when a node with condition type `Ready` and status `Unknown` is rebooted, it typically moves to `Ready` = `False` during reboot,
before finally moving to `Ready` = `True` when done.

This can result in remediation loops: in theory the node has to be considered as healthy while `Ready` = `False`, as long as the configured duration
didn't expire yet. Subsequently, when the duration expires before the node moves to `Ready` = `True`, the node is considered unhealthy and remediated again.

In order to prevent such remediation loops, NHC will ignore unhealthy nodes which don't have any unhealthy condition with expired duration anymore,
but an unhealthy condition with not expired duration.

That means:

- remediation CRs are not deleted during that time
- for escalating remediations, NHC won't proceed to the next remediation

NHC will continue to handle the node as either unhealthy when the duration expires, or as healthy in case no unhealthy condition matches anymore.
