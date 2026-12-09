import {
  SORT_OPTIONS,
  FILTER_ALL,
  QUOTA_TYPES,
  QUOTA_TYPE_VALUES,
  ENDPOINT_TYPES,
} from '../constants'
import type { PricingModel } from '../types'
import {
  getDisplayGroupRatio,
  isFixedEmbeddingPrice,
  isMediaModel,
  mediaPriceUnit,
} from './model-helpers'

// ----------------------------------------------------------------------------
// Filter Utilities
// ----------------------------------------------------------------------------

/**
 * Filter models by search query
 */
export function filterBySearch(
  models: PricingModel[],
  query: string
): PricingModel[] {
  if (!query) return models

  const lowerQuery = query.toLowerCase()
  return models.filter(
    (m) =>
      m.model_name?.toLowerCase().includes(lowerQuery) ||
      m.description?.toLowerCase().includes(lowerQuery) ||
      m.tags?.toLowerCase().includes(lowerQuery) ||
      m.vendor_name?.toLowerCase().includes(lowerQuery)
  )
}

/**
 * Filter models by vendor
 */
export function filterByVendor(
  models: PricingModel[],
  vendor: string
): PricingModel[] {
  if (vendor === FILTER_ALL) return models
  return models.filter((m) => m.vendor_name === vendor)
}

/**
 * Filter models by group
 */
export function filterByGroup(
  models: PricingModel[],
  group: string
): PricingModel[] {
  if (group === FILTER_ALL) return models
  return models.filter((m) => m.enable_groups?.includes(group))
}

/**
 * Filter models by quota type
 */
export function filterByQuotaType(
  models: PricingModel[],
  quotaType: string
): PricingModel[] {
  if (quotaType === QUOTA_TYPES.ALL) return models
  const targetType =
    quotaType === QUOTA_TYPES.TOKEN
      ? QUOTA_TYPE_VALUES.TOKEN
      : QUOTA_TYPE_VALUES.REQUEST
  return models.filter((m) => m.quota_type === targetType)
}

/**
 * Filter models by endpoint type
 */
export function filterByEndpointType(
  models: PricingModel[],
  endpointType: string
): PricingModel[] {
  if (endpointType === ENDPOINT_TYPES.ALL) return models
  return models.filter((m) =>
    m.supported_endpoint_types?.includes(endpointType)
  )
}

/**
 * Get model price for sorting
 */
function getModelPrice(model: PricingModel, selectedGroup?: string): number {
  if (isFixedEmbeddingPrice(model)) {
    return (
      (model.input_price_per_million ?? Number.POSITIVE_INFINITY) *
      getDisplayGroupRatio(model, selectedGroup)
    )
  }
  if (model.acu_quote && !model.payable) return Number.POSITIVE_INFINITY
  return model.quota_type === 0 ? model.model_ratio : model.model_price || 0
}

function priceSortUnit(model: PricingModel): string {
  if (isFixedEmbeddingPrice(model)) return '0-vector'
  if (!isMediaModel(model)) {
    return model.quota_type === 0 ? '0-token' : '4-request'
  }
  if (model.quota_type === 0) return '2-media-token'
  return mediaPriceUnit(model) === 'second' ? '3-second' : '1-image'
}

/**
 * Sort models by specified option
 */
export function sortModels(
  models: PricingModel[],
  sortBy: string,
  selectedGroup?: string
): PricingModel[] {
  const sorted = [...models]
  const byName = (a: PricingModel, b: PricingModel) =>
    (a.model_name || '').localeCompare(b.model_name || '')

  switch (sortBy) {
    case SORT_OPTIONS.NAME:
      sorted.sort(byName)
      break
    case SORT_OPTIONS.PRICE_LOW:
    case SORT_OPTIONS.PRICE_HIGH:
      sorted.sort((a, b) => {
        const unitDifference = priceSortUnit(a).localeCompare(priceSortUnit(b))
        if (unitDifference !== 0) return unitDifference
        // Token-priced media can have separate image-output rates and tiers.
        // Their text-input ratio is not a comparable image generation price.
        if (isMediaModel(a) && a.quota_type === 0) return byName(a, b)
        const left = getModelPrice(a, selectedGroup)
        const right = getModelPrice(b, selectedGroup)
        if (!Number.isFinite(left)) {
          return Number.isFinite(right) ? 1 : byName(a, b)
        }
        if (!Number.isFinite(right)) return -1
        const difference =
          sortBy === SORT_OPTIONS.PRICE_LOW ? left - right : right - left
        return difference || byName(a, b)
      })
      break
  }

  return sorted
}

/**
 * Apply all filters and sorting to models
 */
export function filterAndSortModels(
  models: PricingModel[],
  filters: {
    search: string
    vendor: string
    group: string
    quotaType: string
    endpointType: string
    tag: string
    sortBy: string
  }
): PricingModel[] {
  let result = filterBySearch(models, filters.search)
  result = filterByVendor(result, filters.vendor)
  result = filterByGroup(result, filters.group)
  result = filterByQuotaType(result, filters.quotaType)
  result = filterByEndpointType(result, filters.endpointType)
  result = filterByTag(result, filters.tag)
  result = sortModels(result, filters.sortBy, filters.group)

  return result
}

/**
 * Parse tags from comma-separated string
 */
export function parseTags(tagsString?: string): string[] {
  if (!tagsString) return []
  return tagsString
    .split(/[,;|]/.test(tagsString) ? /[,;|]+/ : /\s+/)
    .map((t) => t.trim())
    .filter(Boolean)
}

/**
 * Extract all unique tags from models
 */
export function extractAllTags(models: PricingModel[]): string[] {
  const tagSet = new Set<string>()

  models.forEach((model) => {
    if (model.tags) {
      const tags = parseTags(model.tags)
      tags.forEach((tag) => {
        tagSet.add(tag.toLowerCase())
      })
    }
  })

  return [...tagSet].sort((a, b) => a.localeCompare(b))
}

/**
 * Filter models by tag
 */
export function filterByTag(
  models: PricingModel[],
  tag: string
): PricingModel[] {
  if (tag === FILTER_ALL) return models

  const tagLower = tag.toLowerCase()
  return models.filter((m) => {
    if (!m.tags) return false
    const modelTags = parseTags(m.tags).map((t) => t.toLowerCase())
    return modelTags.includes(tagLower)
  })
}
