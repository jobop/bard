# Shared by archive-test.sh and automatic-test.sh in their private demo directory.
: "${BARD_TEST_S3:?set a loopback S3 host:port with a private bard-test bucket}"
method=s3
jq '.archives.demo="s3"' server.json > direct.json
mv direct.json server.json
for node in alice bob; do
  jq --arg endpoint "$BARD_TEST_S3" 'del(.archive) | .storage={type:"s3",endpoint:$endpoint,insecure:true,region:"us-east-1",bucket:"bard-test"}' "$node.json" > direct.json
  mv direct.json "$node.json"
done
