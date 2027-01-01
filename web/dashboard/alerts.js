export const services=['Brevo','Resend','Postmark','Other (SMTP)']
export const events=['A backup failed or is overdue','A copy elsewhere failed','A site is down','A deployment failed','A certificate ends in 14 days','A service stopped','The disk is filling up','An account was added or changed','Many wrong passwords']
export const intervals=['Every minute','Every 5 minutes','Every 15 minutes','Off']
export const metrics=['CPU','Memory','Disk usage','Load average']
export const delayText=metric=>metric==='Disk usage'?'Counts at once.':'Counts after five minutes above it.'
export const destinations=m=>[...(m?.email?['Email']:[]),...(m?.slack?['Slack']:[]),...(m?.email&&m?.slack?['Email and Slack']:[])]
