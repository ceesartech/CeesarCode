import React, { useId } from 'react'

const PILOT_TRACK_META = {
  swe: {
    round: 'Unaided Coding',
    flag: 'CQ_VERIFIED_CODING_PILOT=1 make start',
    allowLegacyBoolean: true
  },
  mle: {
    round: 'Unaided ML Coding',
    flag: 'CQ_VERIFIED_CODING_PILOT_MLE=1 make start'
  },
  'quant-research': {
    round: 'Unaided Numerical Coding',
    flag: 'CQ_VERIFIED_CODING_PILOT_QUANT_RESEARCH=1 make start'
  }
}

function getPilotTrackMeta(track) {
  return Object.hasOwn(PILOT_TRACK_META, track) ? PILOT_TRACK_META[track] : null
}

export function codingPilotAvailability(track, config) {
  const meta = getPilotTrackMeta(track)
  if (!meta) return 'other-track'
  if (!config) return 'unchecked'

  const trackMap = config.verifiedCodingPilotTracks
  let enabled
  if (trackMap && typeof trackMap === 'object' && Object.hasOwn(trackMap, track)) {
    enabled = trackMap[track]
  } else if (meta.allowLegacyBoolean) {
    enabled = config.verifiedCodingPilotEnabled
  }

  if (enabled === false) return 'off'
  if (enabled !== true) return 'unknown'
  if (!config.interviewerAuthorized) return 'unpaired'
  return 'ready'
}

export function isPoolUsableForTrack(pool, trackId, pilotAvailability) {
  if (!pool) return false
  if (pool.kind !== 'verified-coding-pilot') return true
  if (pilotAvailability !== 'ready') return false
  const poolTrack = pool.track || 'swe'
  return poolTrack === trackId
}

export function filterUsablePools(pools, trackId, pilotAvailability) {
  const list = Array.isArray(pools) ? pools : []
  return list.filter((pool) => isPoolUsableForTrack(pool, trackId, pilotAvailability))
}

export function resolvePoolSelection(selectedPoolId, pools, trackId, pilotAvailability) {
  if (!selectedPoolId) {
    return { valid: true, selectedPoolId: '', stale: false, pool: null }
  }
  const list = Array.isArray(pools) ? pools : []
  const pool = list.find((item) => item.id === selectedPoolId) || null
  if (!pool) {
    return {
      valid: false,
      selectedPoolId: '',
      stale: true,
      pool: null,
      reason: 'The previously selected question pool is no longer available.'
    }
  }
  if (!isPoolUsableForTrack(pool, trackId, pilotAvailability)) {
    return {
      valid: false,
      selectedPoolId: '',
      stale: true,
      pool,
      reason: 'The selected verified coding pool is no longer available for this track.'
    }
  }
  return { valid: true, selectedPoolId, stale: false, pool }
}

function pilotInstructions(availability, modelReady, busy, track) {
  const meta = getPilotTrackMeta(track) || PILOT_TRACK_META.swe
  switch (availability) {
    case 'other-track':
      return 'Select Software Engineering, ML Engineering, or Quant Research to use the pilot.'
    case 'unchecked':
      return 'Could not confirm pilot availability yet. Reload this page if this message persists.'
    case 'unknown':
      return <>This server does not report pilot availability. Rebuild the local app with <code>{meta.flag}</code> when no interview is running.</>
    case 'off':
      return <>The pilot is off. When no interview is running, start the local HTTPS app with <code>{meta.flag}</code>.</>
    case 'unpaired':
      return <>Run <code>make setup-code</code>, then use <strong>Pair browser</strong> above to enable generation for this browser.</>
    default:
      if (busy) return 'Wait for the current action to finish.'
      if (!modelReady) return 'Choose a provider and model above. Enter a provider key if one is not configured.'
      return 'Fill in Company, Role, and Level above. The pilot always generates one question.'
  }
}

export default function VerifiedCodingPilot({ track, availability, modelReady, busy, onGenerate, theme, buttonStyle }) {
  const titleId = useId()
  const instructionsId = useId()
  const disabled = availability !== 'ready' || !modelReady || busy
  const round = getPilotTrackMeta(track)?.round

  return (
    <section aria-labelledby={titleId} style={{ paddingTop: '12px', borderTop: `1px solid ${theme.border}` }}>
      <h3 id={titleId} style={{ margin: '0 0 4px', fontSize: '14px' }}>Verified coding pilot</h3>
      <p style={{ margin: '0 0 6px', color: theme.textSecondary, fontSize: '12px', lineHeight: '1.5' }}>
        Generate one auto-graded Python problem{round ? ` for ${round}` : ''}. No web search is used.
      </p>
      <p id={instructionsId} aria-live="polite" style={{ margin: '0 0 8px', color: theme.textSecondary, fontSize: '12px', lineHeight: '1.5' }}>
        {pilotInstructions(availability, modelReady, busy, track)}
      </p>
      <button
        type="button"
        aria-describedby={instructionsId}
        onClick={onGenerate}
        disabled={disabled}
        style={buttonStyle('secondary', disabled)}
      >
        Generate verified coding pilot
      </button>
    </section>
  )
}
