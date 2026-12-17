// A trusted runtime adapter can map host callbacks to the same lifecycle.
export async function install(host, bard) {
  const active = await bard.open(host.alias, host.headers)
  const published = await bard.publishFrom(host.alias, host.source)
  await bard.finish(host.alias, active)
  return published
}
