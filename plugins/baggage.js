import { ROOT_CONTEXT, propagation, defaultTextMapGetter, defaultTextMapSetter } from '@opentelemetry/api'
import { W3CBaggagePropagator } from '@opentelemetry/core'

const name = 'bard.load_upstream'
const propagator = new W3CBaggagePropagator()

function value(ctx) {
  return propagation.getBaggage(ctx)?.getEntry(name)?.value
}

export function disabled(ctx) {
  return value(ctx) === 'false'
}

// Carry only the boolean. Never copy arbitrary request data into a tool shell.
export function restrict(ctx, load) {
  if (load === undefined || disabled(ctx)) return ctx
  if (typeof load !== 'boolean') throw new TypeError('loadUpstream must be a boolean')
  const baggage = propagation.createBaggage({ [name]: { value: String(load) } })
  return propagation.setBaggage(ctx, baggage)
}

export function extract(ctx, header) {
  if (Array.isArray(header)) header = header.join(',')
  if (typeof header !== 'string' || Buffer.byteLength(header) > 8192) return ctx
  for (const baggage of header.split(',')) {
    // Parse each member independently. A duplicate true cannot cancel false.
    const item = propagator.extract(ROOT_CONTEXT, { baggage }, defaultTextMapGetter)
    const load = value(item)
    if (load === 'false' || load === 'true') ctx = restrict(ctx, load === 'true')
  }
  return ctx
}

export function inject(ctx, carrier) {
  const load = value(ctx)
  if (load === 'false' || load === 'true') {
    propagator.inject(restrict(ROOT_CONTEXT, load === 'true'), carrier, defaultTextMapSetter)
  }
}
