import assert from 'node:assert/strict'
import test from 'node:test'
import { citedSourceForTopicRecommendation } from '../src/lib/topic-recommendation.ts'

const sources = [
  { workId: 'wk_other', versionId: 'ver_other', title: '另一个作品' },
  { workId: 'wk_topic', versionId: 'ver_cited', title: '话题作品' },
]

test('only the topic work owner can recommend a cited version, pinned to its credit', () => {
  assert.deepEqual(citedSourceForTopicRecommendation('usr_original', 'wk_topic', 'usr_original', sources), {
    workId: 'wk_topic', versionId: 'ver_cited', title: '话题作品',
  })
  assert.equal(citedSourceForTopicRecommendation('usr_shared_work_author', 'wk_topic', 'usr_original', sources), undefined)
})

test('topic work owner gets no recommendation action without a real matching credit', () => {
  assert.equal(citedSourceForTopicRecommendation('usr_original', 'wk_uncredited', 'usr_original', sources), undefined)
  assert.equal(citedSourceForTopicRecommendation(undefined, 'wk_topic', 'usr_original', sources), undefined)
})
