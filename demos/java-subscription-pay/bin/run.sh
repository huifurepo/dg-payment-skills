#!/bin/sh
set -eu
demo_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
demo_jar="$demo_dir/java-subscription-pay-1.0.0.jar"
if [ ! -f "$demo_jar" ]; then demo_jar="$demo_dir/target/java-subscription-pay-1.0.0.jar"; fi
if [ -n "${JAVA_HOME:-}" ]; then demo_java="$JAVA_HOME/bin/java"; else demo_java=java; fi
exec "$demo_java" -jar "$demo_jar" "$@"
