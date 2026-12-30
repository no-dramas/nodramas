# Tells the guided installer (cmd/nodramas) how far a playbook run has got, as one
# JSON object per line in the file $NODRAMAS_PROGRESS names.
#
# Ansible's own JSON output reports a task only once all of it is over, and the
# one task worth watching is a loop over every package. An ordinary run never
# loads this: it is enabled by the installer, through the environment.

from __future__ import annotations

import json
import os

from ansible.plugins.callback import CallbackBase

DOCUMENTATION = """
name: nodramas_progress
type: notification
short_description: writes progress for the guided installer
description:
  - Writes one JSON object per line to the file named by NODRAMAS_PROGRESS.
requirements:
  - enabled by the installer
"""


class CallbackModule(CallbackBase):
    CALLBACK_VERSION = 2.0
    CALLBACK_TYPE = "notification"
    CALLBACK_NAME = "nodramas_progress"
    CALLBACK_NEEDS_ENABLED = True

    def __init__(self):
        super().__init__()
        self._path = os.environ.get("NODRAMAS_PROGRESS")
        if not self._path:
            self.disabled = True

    def _write(self, **event):
        with open(self._path, "a", encoding="utf-8") as f:
            f.write(json.dumps(event) + "\n")

    @staticmethod
    def _message(result):
        r = result.result
        return str(r.get("msg") or r.get("stderr") or "")

    def v2_playbook_on_task_start(self, task, is_conditional):
        self._write(event="task", task=task.get_name().split(" : ")[-1])

    def v2_runner_on_ok(self, result):
        # The packages role says what it is about to install, because a loop only
        # reports an item when it is finished with it.
        plan = result.result.get("ansible_facts", {}).get("packages_plan")
        if plan is not None:
            self._write(event="plan", items=plan)

    def v2_runner_item_on_ok(self, result):
        self._item(result, True)

    def v2_runner_item_on_failed(self, result):
        self._item(result, False)

    def _item(self, result, ok):
        if "packages" in result.task.tags:
            self._write(event="item", item=str(result.result.get("item")), ok=ok,
                        message="" if ok else self._message(result))

    def v2_runner_on_failed(self, result, ignore_errors=False):
        if not ignore_errors:
            self._write(event="failed", message=self._message(result))
