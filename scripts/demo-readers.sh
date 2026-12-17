# Source after demo.sh only in tests that exercise per-publisher reader grants.
# Use disposable credentials for the loopback Store.
export BARD_TEST_ALICE_TOKEN BARD_TEST_BOB_TOKEN
BARD_TEST_ALICE_TOKEN=$(node -p "require('node:crypto').randomBytes(32).toString('hex')")
BARD_TEST_BOB_TOKEN=$(node -p "require('node:crypto').randomBytes(32).toString('hex')")
node --input-type=module <<'JS'
import { readFileSync, writeFileSync } from 'node:fs'
const clients = ['alice', 'bob'].map(publisher => ({ publisher, tokenEnv: 'BARD_TEST_' + publisher.toUpperCase() + '_TOKEN' }))
for (const name of ['archive', 'alice', 'bob']) {
  const file = '.demo/' + name + '.json'
  const config = JSON.parse(readFileSync(file, 'utf8'))
  if (name === 'archive') config.auth = { mode: 'bearer', clients }
  else {
    config.storage.endpoint = 'http://' + config.storage.endpoint
    config.storage.auth = { mode: 'bearer', tokenEnv: clients.find(c => c.publisher === name).tokenEnv }
  }
  writeFileSync(file, JSON.stringify(config))
}
JS
