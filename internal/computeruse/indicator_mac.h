#ifndef GORMLIN_COMPUTER_USE_INDICATOR_MAC_H
#define GORMLIN_COMPUTER_USE_INDICATOR_MAC_H

#include <stdbool.h>

int CUIndicatorShow(const char *content, const char *detail, const char *accessible, const char **cause);
int CUIndicatorUpdate(const char *content, const char *detail, const char *accessible, const char **cause);
int CUIndicatorHide(const char **cause);

#endif
