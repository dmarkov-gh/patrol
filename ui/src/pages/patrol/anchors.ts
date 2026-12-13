export const checkAnchor = (name: string) => 'check-' + name.replace(/\W+/g, '-')
export const configAnchor = (section: string, key: string) => 'config-' + section + '-' + key.replace(/\W+/g, '-')
