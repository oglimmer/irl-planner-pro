import { describe, expect, it } from 'vitest'
import { fireEvent, render } from '@testing-library/vue'
import PeoplePicker from './PeoplePicker.vue'
import { ADA, BEN, CAROL } from '../test/breakouts'

const people = [ADA, BEN, CAROL]

function options(container: Element): string[] {
  return [...container.querySelectorAll('.option span')].map((e) => e.textContent ?? '')
}
function chips(container: Element): string[] {
  return [...container.querySelectorAll('.chip span')].map((e) => e.textContent ?? '')
}
async function open(container: Element, query = '') {
  const input = container.querySelector('input')!
  await fireEvent.focus(input)
  if (query) await fireEvent.update(input, query)
  return input
}

describe('PeoplePicker', () => {
  it('shows the picked people as chips and offers only the others', async () => {
    const { container } = render(PeoplePicker, { props: { people, modelValue: ['ada'] } })
    expect(chips(container)).toEqual(['Ada Lovelace'])
    expect(container.querySelector('.menu')).toBeNull() // closed until focused

    await open(container)
    expect(options(container)).toEqual(['Ben Carter', 'Carol Dubois'])
  })

  it('filters by name or email, ignoring case', async () => {
    const { container } = render(PeoplePicker, { props: { people, modelValue: [] } })
    const input = await open(container, 'CAR')
    expect(options(container)).toEqual(['Ben Carter', 'Carol Dubois']) // "Carter" and "Carol"
    await fireEvent.update(input, 'carol@')
    expect(options(container)).toEqual(['Carol Dubois'])
    await fireEvent.update(input, 'zzz')
    expect(options(container)).toEqual([])
    expect(container.textContent).toContain('Nobody matches.')
  })

  it('hides people that are excluded', async () => {
    const { container } = render(PeoplePicker, { props: { people, modelValue: [], exclude: ['ben'] } })
    await open(container)
    expect(options(container)).toEqual(['Ada Lovelace', 'Carol Dubois'])
  })

  it('adds a person on click and clears the search text', async () => {
    const { container, emitted } = render(PeoplePicker, { props: { people, modelValue: ['ada'] } })
    const input = await open(container, 'ben')
    await fireEvent.mouseDown(container.querySelector('.option')!)
    expect(emitted()['update:modelValue']).toEqual([[['ada', 'ben']]])
    expect((input as HTMLInputElement).value).toBe('')
  })

  it('adds the first match on Enter', async () => {
    const { container, emitted } = render(PeoplePicker, { props: { people, modelValue: [] } })
    const input = await open(container, 'carol')
    await fireEvent.keyDown(input, { key: 'Enter' })
    expect(emitted()['update:modelValue']).toEqual([[['carol']]])
  })

  it('removes a person with the chip button, and the last one with Backspace', async () => {
    const { container, emitted } = render(PeoplePicker, { props: { people, modelValue: ['ada', 'ben'] } })
    await fireEvent.click(container.querySelector('[aria-label="Remove Ada Lovelace"]')!)
    expect(emitted()['update:modelValue'][0]).toEqual([['ben']])

    const input = await open(container)
    await fireEvent.keyDown(input, { key: 'Backspace' })
    expect(emitted()['update:modelValue'][1]).toEqual([['ada']])
  })

  it('keeps the chips when Backspace only deletes search text', async () => {
    const { container, emitted } = render(PeoplePicker, { props: { people, modelValue: ['ada'] } })
    const input = await open(container, 'be')
    await fireEvent.keyDown(input, { key: 'Backspace' })
    expect(emitted()['update:modelValue']).toBeUndefined()
  })

  it('in single mode reports the pick and keeps nothing selected', async () => {
    const { container, emitted } = render(PeoplePicker, { props: { people, single: true } })
    await open(container, 'ben')
    await fireEvent.mouseDown(container.querySelector('.option')!)
    expect(emitted().pick).toEqual([[BEN]])
    expect(emitted()['update:modelValue']).toBeUndefined()
    expect(container.querySelector('.menu')).toBeNull()
  })

  it('closes the list when the field loses focus', async () => {
    const { container } = render(PeoplePicker, { props: { people, modelValue: [] } })
    const input = await open(container)
    expect(container.querySelector('.menu')).not.toBeNull()
    await fireEvent.blur(input)
    expect(container.querySelector('.menu')).toBeNull()
  })

  it('locks the controls when disabled', () => {
    const { container } = render(PeoplePicker, { props: { people, modelValue: ['ada'], disabled: true } })
    expect(container.querySelector('input')!.disabled).toBe(true)
    expect(container.querySelector<HTMLButtonElement>('.chip-x')!.disabled).toBe(true)
  })
})
