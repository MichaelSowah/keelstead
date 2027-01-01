import test from 'node:test'
import assert from 'node:assert/strict'
import {destinations,delayText} from '../dashboard/alerts.js'
import {notifications} from '../review/notifications.js'
test('Email approval contains only the tested settings and the disk rule starts at 80',async()=>{
  const m=notifications()
  assert.equal(m.rules[0].Threshold,80)
  assert.equal(delayText('Disk usage'),'Counts at once.')
  assert.deepEqual(destinations(m),[])
  assert(!await m.save('Email','Save'))
  await m.save('Email','Send test',{key:'sample-key',from:'ops@example.com',service:'Brevo'})
  assert(!JSON.stringify(m).includes('sample-key'))
  await m.save('Email','Save',{password:'sample-password'})
  await m.save('Slack','Connect',{webhook:'sample-webhook'})
  assert(!JSON.stringify(m).includes('sample-'))
  assert.deepEqual(destinations(m),['Email','Slack','Email and Slack'])
})
