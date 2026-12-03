#!/bin/sh
# A new root key called $1, made at random and put in front of the ones we
# have: it wraps every data key from the next start, and the others still
# unwrap. It prints the IDs, and never a key.
current=$(cat tmp/root.keys 2>/dev/null || echo "r1:YSByb290IGtleSBmb3IgbGFwdG9wcywgbm90IHByb2Q=")
echo "$1:$(head -c 32 /dev/urandom | base64),$current" > tmp/root.keys
echo "root keys, newest first: $(sed 's/:[^,]*//g' tmp/root.keys)"
