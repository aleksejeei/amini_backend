# User routes

Реализованные user/device routes описаны в [Authentication, users и devices API](auth.md):

- `GET /users?q=&limit=&cursor=`
- `GET /users/me`
- `GET /users/{user_id}/keys`
- `GET /devices`
- `POST /devices`
- `DELETE /devices/{device_id}`

Старые per-user public key endpoint'ы удалены и не поддерживаются. В MVP ключ привязан к устройству, а не к пользователю напрямую.
