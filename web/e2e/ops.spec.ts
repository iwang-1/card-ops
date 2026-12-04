import { test, expect } from '@playwright/test'

test('intake with a bad row, audit, ship, and summary counts', async ({ page }) => {
  await page.goto('/')
  await page.getByLabel('cards csv').fill('A1,Charizard,Base,NM,500.00\nB2,Pikachu,Base,MINT,9.00\nC3,Mew,Promo,LP,40.00')
  await page.getByRole('button', { name: 'Submit batch' }).click()
  await expect(page.getByRole('status')).toContainText('Accepted 2, rejected 1')
  await expect(page.getByRole('status')).toContainText('B2 condition must be one of')
  await expect(page.getByTestId('summary')).toContainText('RECEIVED: 2')
  await page.getByRole('button', { name: 'Audit A1' }).click()
  await expect(page.getByTestId('status-A1')).toHaveText('AUDITED')
  await page.getByRole('button', { name: 'Ship A1' }).click()
  await expect(page.getByTestId('status-A1')).toHaveText('SHIPPED')
  await expect(page.getByTestId('summary')).toContainText('RECEIVED: 1 · AUDITED: 0 · SHIPPED: 1')
})
