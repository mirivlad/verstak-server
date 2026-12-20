# Контейнер и Portainer

## Portainer и системный Nginx на одном Linux-хосте

Для этого варианта используйте [`compose.portainer.host-nginx.yml`](../compose.portainer.host-nginx.yml).
В Portainer выберите **Stacks → Add stack → Git repository**, укажите
`https://github.com/mirivlad/verstak-server`, ветку `main` и путь к
Compose-файлу `compose.portainer.host-nginx.yml`. Можно также вставить этот
файл в Web editor. Для включения Web и MCP задайте `VERSTAK_WEB_ENABLED=true` и следуйте [инструкции единого сервера](web.ru.md). Задайте переменные стека:

- `VERSTAK_PUBLIC_URL` — публичный HTTPS URL, например `https://sync.example.org`;
- `VERSTAK_BOOTSTRAP_ADMIN_PASSWORD` — пароль первого администратора длиной
  не менее 12 символов;
- `VERSTAK_BOOTSTRAP_ADMIN_USER` — необязательно, по умолчанию `admin`;
- `VERSTAK_IMAGE_TAG` — необязательно, по умолчанию `latest`.

После **Deploy the stack** сервер сам создаст администратора, если его ещё
нет в томе. Пароль сохраняется в `config.yml` только в виде bcrypt-хеша;
переменная окружения остаётся видимой администраторам Docker/Portainer.
После первого входа удалите `VERSTAK_BOOTSTRAP_ADMIN_PASSWORD` из переменных
стека и обновите стек. Повторный запуск не меняет уже созданный пароль.

Контейнер использует host network, но слушает только `127.0.0.1:47732`.
Системный Nginx на том же хосте направьте на этот адрес:

```nginx
location / {
    proxy_pass http://127.0.0.1:47732;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $remote_addr;
    client_max_body_size 300m;
}
```

Nginx должен обслуживать HTTPS на отдельном домене, совпадающем с
`VERSTAK_PUBLIC_URL`; подпуть не поддерживается. Проверьте `/readyz` и вход
по `/admin/login`. В этом варианте не требуется Docker-сеть для прокси,
публикация порта или отдельный контейнер для создания администратора.
Host network даёт контейнеру доступ к сетевому пространству хоста, поэтому
используйте этот файл только для доверенного образа на Linux-хосте с
системным Nginx.

## Portainer и контейнерный reverse proxy

После каждого push в `main` GitHub Actions проверяет и публикует единый образ для Linux amd64 с тегами `latest`, `main` и `sha-<12 символов коммита>`. Публикация релиза обновляет только тег версии. В вариантах compose.portainer* Web выключен по умолчанию. При включённом Web панель открывается по /sync/, вход администратора по /sync/admin/login.

## Установка

1. Создайте Docker-сеть для прокси и сервера, например `proxy`. Прокси должен
   быть подключён к этой сети. Сеть не должна содержать недоверенных
   контейнеров, если доверенный прокси задан её CIDR.
2. В Portainer откройте **Stacks → Add stack → Web editor** и вставьте
   [`compose.portainer.yml`](../compose.portainer.yml). Задайте переменные стека:
   `VERSTAK_PUBLIC_URL` (например, `https://sync.example.org`),
   `VERSTAK_TRUSTED_PROXIES` (IP/CIDR *только* вашего прокси). При другом имени
   сети задайте `VERSTAK_PROXY_NETWORK`. По умолчанию образ использует тег
   `latest`; для закрепления версии задайте необязательный `VERSTAK_IMAGE_TAG`
   (версия или `sha-*`). Разверните стек.
3. Настройте прокси на `http://sync-server:47732` внутри этой сети. Он должен
   сохранять `Host` и передавать `X-Forwarded-Proto` и `X-Forwarded-For`.
   Для одного прокси перезаписывайте входящий `X-Forwarded-For`, иначе клиент
   сможет подставить ложный IP в заголовок.
   Пример для nginx:

   ```nginx
   location / {
       proxy_pass http://sync-server:47732;
       proxy_set_header Host $host;
       proxy_set_header X-Forwarded-Proto $scheme;
       proxy_set_header X-Forwarded-For $remote_addr;
       client_max_body_size 300m;
   }
   ```

   Размещайте сервер на корне отдельного HTTPS-домена, не на подпути:
   веб-маршруты и cookie используют абсолютные пути. Порт контейнера не
   публикуется на хосте; `0.0.0.0` внутри контейнера нужен для доступа прокси.
   Не доверяйте всем адресам (`0.0.0.0/0`). Если IP прокси динамический,
   закрепите его либо используйте выделенную сеть только для прокси и сервера.
4. При первом запуске задайте VERSTAK_BOOTSTRAP_ADMIN_PASSWORD по инструкции выше. Удалите переменную после создания администратора.

## Обновление и восстановление

Перед обновлением остановите сервер и сохраните **весь** том `/data`: SQLite
работает в WAL-режиме, поэтому копирование только `server.db` во время работы
не является корректной резервной копией. Например, после создания каталога
`/srv/verstak-backups` на Docker-хосте:

```bash
docker run --rm --user 0 --network none \
  -v '<имя-стека>_verstak-data:/data:ro' -v '/srv/verstak-backups:/backup' \
  --entrypoint tar ghcr.io/mirivlad/verstak-server:<текущий-тег> \
  -C /data -czf /backup/verstak-data-before-update.tar.gz .
```

Проверьте целостность архива и храните копию отдельно от хоста. Затем измените
`VERSTAK_IMAGE_TAG` в Portainer при закреплённой версии либо оставьте `latest`.
В обоих случаях выполните повторный pull и redeploy (в Portainer включите
**Re-pull image**), затем проверьте `/readyz`, вход и синхронизацию клиента:
одна лишь публикация нового `latest` не обновляет работающий контейнер.

Откат на старый образ после миграции схемы не гарантирован. Для отката
остановите сервер, восстановите **весь** `/data` из снимка перед обновлением
в отдельный пустой том и только затем запускайте прежний образ. Не
восстанавливайте архив поверх работающей базы. Восстановление можно проверить
на временном томе и тестовом контейнере до переключения рабочего стека.
