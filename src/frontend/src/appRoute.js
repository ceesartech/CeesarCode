const HOME_ROUTE = Object.freeze({
  view: 'home',
  problemId: null,
  interviewIntent: null
})

export function parseRouteFromHash(hash) {
  if (typeof hash !== 'string' || hash === '' || hash === '#' || hash === '#home') {
    return { ...HOME_ROUTE }
  }

  if (hash === '#interview') {
    return { view: 'interview', problemId: null, interviewIntent: 'start' }
  }

  if (hash === '#resume-interview') {
    return { view: 'interview', problemId: null, interviewIntent: 'resume' }
  }

  if (hash === '#practice') {
    return { view: 'practice', problemId: null, interviewIntent: null }
  }

  if (hash.startsWith('#problem=')) {
    const rawProblem = hash.slice('#problem='.length).split('&')[0]
    if (!rawProblem) {
      return { ...HOME_ROUTE }
    }
    try {
      const problemId = decodeURIComponent(rawProblem)
      if (!problemId) {
        return { ...HOME_ROUTE }
      }
      return { view: 'practice', problemId, interviewIntent: null }
    } catch {
      return { ...HOME_ROUTE }
    }
  }

  return { ...HOME_ROUTE }
}

export function routeToHash(route) {
  if (!route || route.view === 'home') {
    return ''
  }

  if (route.view === 'interview') {
    return route.interviewIntent === 'resume' ? '#resume-interview' : '#interview'
  }

  if (route.view === 'practice') {
    if (typeof route.problemId === 'string' && route.problemId.length > 0) {
      return `#problem=${encodeURIComponent(route.problemId)}`
    }
    return '#practice'
  }

  return ''
}
