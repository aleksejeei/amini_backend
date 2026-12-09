# Chat routes

Chat API находится в стадии реализации этапа 2 и в текущей сборке не регистрируется.

Старые endpoint'ы `/chats/direct` и `/chats/group` удалены как legacy. Итоговый контракт будет использовать чистый `POST /chats` с `type=direct|group` и зашифрованную message model из [MVP-ТЗ](../TZ_AMINI_MVP.md).
