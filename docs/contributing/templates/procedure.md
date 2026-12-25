# Procedure title: start with a verb

One or two sentences: what you have at the end, and when to do this.

## Prerequisites

- A fact that must be true before you start.
- Another one.

## Procedure

1. On the installer host, open `group_vars/all/cluster.yml` and set:

    ```yaml
    setting: <value>
    ```

    `<value>` is what the placeholder stands for.

2. Apply the change:

    ```bash
    ./sk8s.sh deploy
    ```

## Verification

- Run the command that shows the result:

    ```bash
    kubectl get nodes
    ```

    Example output:

    ```text
    NAME           STATUS   ROLES           AGE   VERSION
    lab-cp-1       Ready    control-plane   12d   v1.37.4
    ```

## Troubleshooting

| You see | Cause | Do this |
|---|---|---|
| The message, as it appears | Why it happens | The fix |
