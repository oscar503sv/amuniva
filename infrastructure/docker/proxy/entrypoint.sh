#!/bin/sh
# Only a public, password-free project DSN may enter the document. Derive the
# origin and the fixed upstream together so a DSN change cannot leave stale CSP.
set -eu
export LC_ALL=C
unset SENTRY_CSP SENTRY_ORIGIN SENTRY_HOST SENTRY_PROJECT
mkdir -p /tmp/spa
if [ -n "${SENTRY_DSN:-}" ]; then
    invalid() { echo 'Invalid public monitoring configuration' >&2; exit 1; }
    environment=${SENTRY_ENVIRONMENT:-development}
    release=${SENTRY_RELEASE:-local}
    for value in "$SENTRY_DSN" "$environment" "$release"; do
        case "$value" in *[![:graph:]]*) invalid ;; esac
    done
    for value in "$environment" "$release"; do
        printf '%s\n' "$value" | grep -Eq '^[a-zA-Z0-9_.-]{1,64}$' || invalid
    done
    printf '%s\n' "$SENTRY_DSN" | grep -Eq '^https://[a-zA-Z0-9_]+@[a-zA-Z0-9.-]+(:[0-9]{1,5})?/[0-9]+$' || invalid
    endpoint=${SENTRY_DSN#*@}
    export SENTRY_HOST=${endpoint%/*} SENTRY_PROJECT=${endpoint##*/}
    case "$SENTRY_HOST" in
        *:*) port=${SENTRY_HOST##*:}; [ "$port" -ge 1 ] && [ "$port" -le 65535 ] || invalid ;;
    esac
    export SENTRY_ORIGIN="https://$SENTRY_HOST"
    export SENTRY_CSP=" $SENTRY_ORIGIN"
    sed "s|</head>|<meta name=\"amuniva-monitoring\" content=\"$SENTRY_DSN\" data-environment=\"$environment\" data-release=\"$release\"></head>|" /srv/index.html > /tmp/spa/index.html
else
    cp /srv/index.html /tmp/spa/index.html
fi
unset SENTRY_DSN
exec caddy "$@"
