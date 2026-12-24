FROM docker.io/library/php@sha256:9fb1ae5da3e6593cf37d1194317f3334325f5fbd8f75f7c6d9dba6467e1ceba5
RUN docker-php-ext-install -j1 mysqli pdo_mysql \
    && mkdir -p /run/mysqld \
    && printf 'mysqli.default_socket=/run/mysqld/mysqld.sock\npdo_mysql.default_socket=/run/mysqld/mysqld.sock\n' \
       > /usr/local/etc/php/conf.d/nusapanel-database.ini
