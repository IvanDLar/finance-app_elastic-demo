#!/usr/bin/env bash
# The old script provisioned a public host before checking authentication.
echo 'Use deploy/terraform instead. The EC2 gateway requires invite-only Cognito sign-in. See README.md.' >&2
exit 1
