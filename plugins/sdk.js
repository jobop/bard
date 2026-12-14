import { candidate, journal } from './shell.js'
import {
  ROOT_CONTEXT,
  trace,
  defaultTextMapGetter,
  defaultTextMapSetter,
} from '@opentelemetry/api'
import { W3CTraceContextPropagator } from '@opentelemetry/core'
import {
  BasicTracerProvider,
  SimpleSpanProcessor,
  AlwaysOnSampler,
} from '@opentelemetry/sdk-trace-base'
import {
  OTLPExporterBase,
  getSharedConfigurationDefaults,
} from '@opentelemetry/otlp-exporter-base'
import {
  createOtlpHttpExportDelegate,
  httpAgentFactoryFromOptions,
} from '@opentelemetry/otlp-exporter-base/node-http'
import { ProtobufTraceSerializer } from '@opentelemetry/otlp-transformer'

// Keep the harness's global provider and exporter untouched.
export function setup(harness) {
  const port = Number(process.env.BARD_OTLP_PORT)
  if (!Number.isInteger(port) || port < 1 || port > 65535) return
  // Never forward OTEL_EXPORTER_OTLP_HEADERS from a user's remote collector.
  const exporter = new OTLPExporterBase(
    createOtlpHttpExportDelegate(
      {
        ...getSharedConfigurationDefaults(),
        url: 'http://127.0.0.1:' + port + '/v1/traces',
        headers: async () => ({ 'Content-Type': 'application/x-protobuf' }),
        agentFactory: httpAgentFactoryFromOptions({ keepAlive: true }),
        timeoutMillis: 800,
      },
      ProtobufTraceSerializer,
    ),
  )
  return instrumentation(
    harness,
    exporter,
    process.env.DSH_BARD_TRACEPARENT || process.env.BARD_TRACEPARENT,
    journal(port),
  )
}

export function instrumentation(harness, exporter, incoming, local) {
  const provider = new BasicTracerProvider({
    sampler: new AlwaysOnSampler(),
    spanProcessors: [new SimpleSpanProcessor(exporter)],
  })
  const tracer = provider.getTracer('bard.discovery')
  const propagator = new W3CTraceContextPropagator()
  const outer = propagator.extract(
    ROOT_CONTEXT,
    { traceparent: incoming },
    defaultTextMapGetter,
  )
  const sessions = new Map()
  function emit(id, kind, parent, sequence = 0) {
    const span = tracer.startSpan(
      'bard.' + kind,
      {
        attributes: {
          'gen_ai.conversation.id': id,
          'bard.harness': harness,
          'bard.sequence': sequence,
        },
      },
      parent,
    )
    span.end()
    return trace.setSpan(parent, span)
  }
  function open(id, parent = outer) {
    if (!sessions.has(id)) {
      if (sessions.size >= 256) sessions.delete(sessions.keys().next().value)
      sessions.set(id, {
        root: emit(id, 'open', parent),
        pending: new Map(),
        sequence: 0,
        parent,
      })
    }
    return sessions.get(id)
  }
  function dispatch(id, call, shell = false) {
    const s = open(id)
    if (!s.pending.has(call)) {
      if (s.pending.size >= 256) s.pending.delete(s.pending.keys().next().value)
      const entry = shell
        ? candidate(s.root, ++s.sequence)
        : { context: emit(id, 'dispatch', s.root, ++s.sequence) }
      s.pending.set(call, entry)
      if (entry.spanId) local?.note(entry)
    }
    return s.pending.get(call).context
  }
  function shell(id, call) {
    const carrier = {}
    propagator.inject(dispatch(id, call, true), carrier, defaultTextMapSetter)
    const parent = trace.getSpanContext(open(id).parent)
    return {
      BARD_TRACEPARENT: carrier.traceparent,
      BARD_INVOCATION: parent ? parent.traceId + '/' + parent.spanId : '',
    }
  }
  function child(id, call, childID) {
    if (id && call && childID && childID !== id)
      open(childID, dispatch(id, call))
  }
  function receive(id, call) {
    const s = sessions.get(id)
    const parent = s?.pending.get(call)
    if (!parent) return
    s.pending.delete(call)
    if (parent.spanId) local?.note(parent, ++s.sequence)
    else emit(id, 'receive', parent.context, ++s.sequence)
  }
  return {
    open,
    child,
    dispatch,
    shell,
    receive,
    flush: () => Promise.all([provider.forceFlush().catch(() => {}), local?.flush()]),
  }
}
